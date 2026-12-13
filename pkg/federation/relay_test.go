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
