package federation

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

// Two coordinators in different trust domains: an org-b agent bids into an
// org-a auction via coordinator B's authorized relay. Every relayed proof is
// re-verified at A, so B can censor but not forge.
func TestFederatedRelayOverMTLS(t *testing.T) {
	ca, err := transport.NewDevCA()
	if err != nil {
		t.Fatal(err)
	}
	certOf := func(spiffe, dns string) tls.Certificate {
		names := []string{}
		if dns != "" {
			names = append(names, dns)
		}
		c, err := ca.Issue(spiffe, names...)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Coordinator A (org-a) accepts relays only from B's coordinator identity.
	coordA := auction.NewCoordinator(audit.New(),
		auction.WithFederatedPeers("spiffe://org-b/coord-b"))
	srvA := transport.NewServer(coordA, ca.Pool, certOf("spiffe://org-a/coordinator", "swarmnet.test"))
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvA.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srvA.Serve(ln)

	dial := func(spiffe string) *transport.Client {
		cl, err := transport.Dial(ln.Addr().String(),
			transport.ClientConfig(ca.Pool, certOf(spiffe, ""), "swarmnet.test"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.CloseConn() })
		return cl
	}

	// Coordinator B (org-b), driven in-process through its bound session.
	coordB := auction.NewCoordinator(audit.New())
	_, agentPriv, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{
		AgentID:      "agent-b0",
		SPIFFEID:     "spiffe://org-b/agent-b0",
		Capabilities: []string{"bid"},
		CostPerTask:  7,
	}
	card.Sign(agentPriv)
	sessB := coordB.Session("spiffe://org-b/agent-b0")
	if err := sessB.Register(card); err != nil {
		t.Fatal(err)
	}
	if err := coordB.Open("fed-1", "bid"); err != nil {
		t.Fatal(err)
	}
	bid := &a2a.TaskBid{AuctionID: "fed-1", AgentID: "agent-b0", Price: 7}
	rand.Read(bid.Nonce[:])
	bid.Sign(agentPriv)
	if err := sessB.Commit("fed-1", "agent-b0", bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := sessB.Reveal(bid); err != nil {
		t.Fatal(err)
	}

	// B's coordinator opens the same auction at A and relays B's bids.
	peer := dial("spiffe://org-b/coord-b")
	if err := peer.Open("fed-1", "bid"); err != nil {
		t.Fatal(err)
	}
	n, err := RelayAuction(peer, coordB, "fed-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("relayed %d bids, want 1", n)
	}

	// An unauthorized identity cannot relay.
	stranger := dial("spiffe://org-a/stranger")
	if _, err := RelayAuction(stranger, coordB, "fed-1"); err == nil {
		t.Fatal("relay from unauthorized identity accepted")
	}

	res, err := peer.Settle("fed-1")
	if err != nil {
		t.Fatal(err)
	}
	if res.WinnerID != "agent-b0" || res.TotalBids != 1 {
		t.Fatalf("result = %+v", res)
	}
}

// Federated negotiation over mTLS: coordinator A hosts a negotiation whose
// responder is a bare org-b SPIFFE ID (pending — never registers at A).
// Coordinator B relays b0's card+signed offer; A admits it, binds the
// responder, and the initiator accepts the cross-domain agreement.
func TestFederatedNegRelayOverMTLS(t *testing.T) {
	ca, err := transport.NewDevCA()
	if err != nil {
		t.Fatal(err)
	}
	certOf := func(spiffe, dns string) tls.Certificate {
		names := []string{}
		if dns != "" {
			names = append(names, dns)
		}
		c, err := ca.Issue(spiffe, names...)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	coordA := auction.NewCoordinator(audit.New(),
		auction.WithFederatedPeers("spiffe://org-b/coord-b"))
	srvA := transport.NewServer(coordA, ca.Pool, certOf("spiffe://org-a/coordinator", "swarmnet.test"))
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvA.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srvA.Serve(ln)

	dial := func(spiffe string) *transport.Client {
		cl, err := transport.Dial(ln.Addr().String(),
			transport.ClientConfig(ca.Pool, certOf(spiffe, ""), "swarmnet.test"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.CloseConn() })
		return cl
	}

	// Initiator on org-a opens toward the pending org-b responder.
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	cardA := a2a.CapabilityCard{AgentID: "agent-a0", SPIFFEID: "spiffe://org-a/agent-a0", Capabilities: []string{"bid"}}
	cardA.Sign(privA)
	agentA := dial("spiffe://org-a/agent-a0")
	if _, err := agentA.Register(cardA); err != nil {
		t.Fatal(err)
	}
	if err := agentA.OpenNegotiation("neg-x", "spiffe://org-b/agent-b0", "bid"); err != nil {
		t.Fatal(err)
	}
	o0 := &a2a.Offer{NegotiationID: "neg-x", Round: 0, AgentID: "agent-a0", Price: 100}
	o0.Sign(privA)
	if err := agentA.Offer(o0); err != nil {
		t.Fatal(err)
	}

	// Responder's offer arrives only through B's coordinator relay — agent-b0
	// never registers or even dials A.
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	cardB := a2a.CapabilityCard{AgentID: "agent-b0", SPIFFEID: "spiffe://org-b/agent-b0", Capabilities: []string{"bid"}}
	cardB.Sign(privB)
	o1 := &a2a.Offer{NegotiationID: "neg-x", Round: 1, AgentID: "agent-b0", Price: 85}
	o1.Sign(privB)
	peerB := dial("spiffe://org-b/coord-b")
	if err := RelayOffer(peerB, cardB, o1); err != nil {
		t.Fatal(err)
	}

	// The initiator accepts the standing cross-domain offer.
	ag, err := agentA.Accept("neg-x")
	if err != nil {
		t.Fatal(err)
	}
	if ag.ResponderID != "agent-b0" || ag.Price != 85 || ag.Rounds != 2 {
		t.Fatalf("agreement = %+v", ag)
	}

	// Relay into a closed negotiation fails.
	o2 := &a2a.Offer{NegotiationID: "neg-x", Round: 2, AgentID: "agent-b0", Price: 1}
	o2.Sign(privB)
	if err := RelayOffer(peerB, cardB, o2); err == nil {
		t.Fatal("relay into closed negotiation accepted")
	}
	// A non-peer identity cannot relay offers at all.
	stranger := dial("spiffe://org-a/stranger")
	if err := RelayOffer(stranger, cardB, o1); err == nil {
		t.Fatal("relay offer from unauthorized identity accepted")
	}
}
