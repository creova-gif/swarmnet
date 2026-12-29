package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

type client struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
}

func dialServer(t *testing.T, pool *x509.CertPool, cert tls.Certificate, addr string) *client {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, ClientConfig(pool, cert, "swarmnet.test"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c := &client{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}
	t.Cleanup(func() { conn.Close() })
	return c
}

func (c *client) call(t *testing.T, req request) reply {
	t.Helper()
	if err := c.enc.Encode(req); err != nil {
		t.Fatal(err)
	}
	var r reply
	if err := c.dec.Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAuctionOverMTLS(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")

	coord := auction.NewCoordinator(audit.New())
	srv := NewServer(coord, ca.Pool, serverCert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerConfig(ca.Pool, serverCert))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	addr := ln.Addr().String()

	// Two agents, each with its own SVID.
	privs := make([]ed25519.PrivateKey, 2)
	clients := make([]*client, 2)
	for i := range clients {
		spiffe := fmt.Sprintf("spiffe://swarmnet/agent-%d", i)
		cert := svid(t, ca, spiffe, "")
		clients[i] = dialServer(t, ca.Pool, cert, addr)
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%d", i),
			SPIFFEID:     spiffe,
			Capabilities: []string{"bid"},
			CostPerTask:  10 + float64(i),
		}
		card.Sign(priv)
		r := clients[i].call(t, request{Op: "register", Card: &card})
		if !r.OK {
			t.Fatalf("register %d: %s", i, r.Error)
		}
		if r.Peer != spiffe {
			t.Fatalf("peer = %q, want %q", r.Peer, spiffe)
		}
	}

	if r := clients[0].call(t, request{Op: "open", Auction: "net-1", Capability: "bid"}); !r.OK {
		t.Fatalf("open: %s", r.Error)
	}
	for i, cl := range clients {
		bid := &a2a.TaskBid{
			AuctionID: "net-1",
			AgentID:   fmt.Sprintf("agent-%d", i),
			Price:     10 + float64(i),
		}
		if _, err := rand.Read(bid.Nonce[:]); err != nil {
			t.Fatal(err)
		}
		bid.Sign(privs[i])
		cm := bid.Commitment()
		r := cl.call(t, request{Op: "commit", Auction: "net-1", Agent: bid.AgentID,
			Commit: base64.StdEncoding.EncodeToString(cm[:])})
		if !r.OK {
			t.Fatalf("commit %d: %s", i, r.Error)
		}
		if r := cl.call(t, request{Op: "reveal", Bid: bid}); !r.OK {
			t.Fatalf("reveal %d: %s", i, r.Error)
		}
	}

	// Cross-identity reveal over the wire is rejected by the bound session.
	stray := &a2a.TaskBid{AuctionID: "net-1", AgentID: "agent-0", Price: 1}
	stray.Sign(privs[0])
	if r := clients[1].call(t, request{Op: "reveal", Bid: stray}); r.OK || r.Error == "" {
		t.Fatalf("cross-identity reveal accepted: %+v", r)
	}

	r := clients[0].call(t, request{Op: "close", Auction: "net-1"})
	if !r.OK || r.Result == nil {
		t.Fatalf("close: %+v", r)
	}
	if r.Result.WinnerID != "agent-0" || r.Result.TotalBids != 2 {
		t.Fatalf("result = %+v", r.Result)
	}
}

// Two registered agents negotiate over the wire: signed offers alternate
// through bound sessions, an out-of-turn offer is rejected, and accept
// returns the agreement — all identity-gated by the mTLS SVID.
func TestNegotiationOverMTLS(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")

	coord := auction.NewCoordinator(audit.New())
	srv := NewServer(coord, ca.Pool, serverCert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerConfig(ca.Pool, serverCert))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	addr := ln.Addr().String()

	privs := make([]ed25519.PrivateKey, 2)
	clients := make([]*client, 2)
	for i := range clients {
		spiffe := fmt.Sprintf("spiffe://swarmnet/agent-%d", i)
		clients[i] = dialServer(t, ca.Pool, svid(t, ca, spiffe, ""), addr)
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%d", i),
			SPIFFEID:     spiffe,
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if r := clients[i].call(t, request{Op: "register", Card: &card}); !r.OK {
			t.Fatalf("register %d: %s", i, r.Error)
		}
	}
	offer := func(agent, round int, price float64) *a2a.Offer {
		o := &a2a.Offer{
			NegotiationID: "n1",
			Round:         round,
			AgentID:       fmt.Sprintf("agent-%d", agent),
			Price:         price,
		}
		o.Sign(privs[agent])
		return o
	}

	if r := clients[0].call(t, request{Op: "neg-open", Neg: "n1", Agent: "agent-1", Capability: "bid"}); !r.OK {
		t.Fatalf("neg-open: %s", r.Error)
	}
	if r := clients[0].call(t, request{Op: "neg-offer", Offer: offer(0, 0, 100)}); !r.OK {
		t.Fatalf("offer 0: %s", r.Error)
	}
	// Initiator can't move twice in a row.
	if r := clients[0].call(t, request{Op: "neg-offer", Offer: offer(0, 1, 95)}); r.OK {
		t.Fatal("out-of-turn offer accepted")
	}
	if r := clients[1].call(t, request{Op: "neg-offer", Offer: offer(1, 1, 90)}); !r.OK {
		t.Fatalf("offer 1: %s", r.Error)
	}
	r := clients[0].call(t, request{Op: "neg-accept", Neg: "n1"})
	if !r.OK || r.Agreement == nil {
		t.Fatalf("neg-accept: %+v", r)
	}
	if r.Agreement.Price != 90 || r.Agreement.Rounds != 2 {
		t.Fatalf("agreement = %+v", r.Agreement)
	}
}

// Three registered agents negotiate over the wire: neg-mopen binds all
// parties, unanimous accept forms the agreement, and neg-fulfill anchors
// a signed deliverable the status snapshot surfaces.
func TestMultiPartyFulfillOverMTLS(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")

	coord := auction.NewCoordinator(audit.New())
	srv := NewServer(coord, ca.Pool, serverCert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerConfig(ca.Pool, serverCert))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	addr := ln.Addr().String()

	privs := make([]ed25519.PrivateKey, 3)
	clients := make([]*client, 3)
	for i := range clients {
		spiffe := fmt.Sprintf("spiffe://swarmnet/agent-%d", i)
		clients[i] = dialServer(t, ca.Pool, svid(t, ca, spiffe, ""), addr)
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%d", i),
			SPIFFEID:     spiffe,
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if r := clients[i].call(t, request{Op: "register", Card: &card}); !r.OK {
			t.Fatalf("register %d: %s", i, r.Error)
		}
	}

	if r := clients[0].call(t, request{Op: "neg-mopen", Neg: "n1",
		Parties: []string{"agent-1", "agent-2"}, Capability: "bid"}); !r.OK {
		t.Fatalf("neg-mopen: %s", r.Error)
	}
	o := &a2a.Offer{NegotiationID: "n1", Round: 0, AgentID: "agent-0", Price: 100}
	o.Sign(privs[0])
	if r := clients[0].call(t, request{Op: "neg-offer", Offer: o}); !r.OK {
		t.Fatalf("offer: %s", r.Error)
	}
	// First accept leaves the session open — consent isn't unanimous yet.
	if r := clients[1].call(t, request{Op: "neg-accept", Neg: "n1"}); !r.OK || r.Agreement != nil {
		t.Fatalf("partial accept: %+v", r)
	}
	r := clients[2].call(t, request{Op: "neg-accept", Neg: "n1"})
	if !r.OK || r.Agreement == nil || r.Agreement.Price != 100 || len(r.Agreement.Parties) != 3 {
		t.Fatalf("unanimous accept: %+v", r)
	}
	// Provider anchors a signed deliverable.
	f := &a2a.Fulfillment{NegotiationID: "n1", Peer: "spiffe://swarmnet/agent-1", URI: "ipfs://deliv"}
	f.Hash = [32]byte{0xde, 0xad}
	f.Sign(privs[1])
	if r := clients[1].call(t, request{Op: "neg-fulfill", Neg: "n1", Fulfill: f}); !r.OK {
		t.Fatalf("neg-fulfill: %s", r.Error)
	}
	// A party's forged fulfillment is rejected.
	bad := &a2a.Fulfillment{NegotiationID: "n1", Peer: "spiffe://swarmnet/agent-2"}
	bad.Sign(privs[0])
	if r := clients[2].call(t, request{Op: "neg-fulfill", Neg: "n1", Fulfill: bad}); r.OK {
		t.Fatal("forged fulfillment accepted")
	}
	st := clients[0].call(t, request{Op: "status"})
	if !st.OK || st.Status == nil || len(st.Status.Negotiations) != 1 {
		t.Fatalf("status: %+v", st)
	}
	n := st.Status.Negotiations[0]
	if len(n.Fulfillments) != 1 || n.Fulfillments[0].URI != "ipfs://deliv" || len(n.Parties) != 3 {
		t.Fatalf("negotiation = %+v", n)
	}
}

func TestChainOverMTLS(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")

	coord := auction.NewCoordinator(audit.New())
	srv := NewServer(coord, ca.Pool, serverCert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerConfig(ca.Pool, serverCert))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	addr := ln.Addr().String()

	privs := make([]ed25519.PrivateKey, 3)
	clients := make([]*client, 3)
	for i := range clients {
		spiffe := fmt.Sprintf("spiffe://swarmnet/agent-%d", i)
		clients[i] = dialServer(t, ca.Pool, svid(t, ca, spiffe, ""), addr)
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%d", i),
			SPIFFEID:     spiffe,
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if r := clients[i].call(t, request{Op: "register", Card: &card}); !r.OK {
			t.Fatalf("register %d: %s", i, r.Error)
		}
	}

	if r := clients[0].call(t, request{Op: "neg-open", Neg: "n1", Agent: "agent-1", Capability: "bid"}); !r.OK {
		t.Fatalf("neg-open: %s", r.Error)
	}
	o := &a2a.Offer{NegotiationID: "n1", Round: 0, AgentID: "agent-0", Price: 80}
	o.Sign(privs[0])
	if r := clients[0].call(t, request{Op: "neg-offer", Offer: o}); !r.OK {
		t.Fatalf("offer: %s", r.Error)
	}
	if r := clients[1].call(t, request{Op: "neg-accept", Neg: "n1"}); !r.OK || r.Agreement == nil {
		t.Fatalf("accept: %+v", r)
	}
	// A non-party cannot chain the deal.
	if r := clients[2].call(t, request{Op: "neg-chain", Neg: "n1", Auction: "exec-x"}); r.OK {
		t.Fatal("non-party chain accepted")
	}
	if r := clients[0].call(t, request{Op: "neg-chain", Neg: "n1", Auction: "exec-1"}); !r.OK {
		t.Fatalf("neg-chain: %s", r.Error)
	}
	// Over-reserve reveal is rejected; under-reserve clears.
	b2 := &a2a.TaskBid{AuctionID: "exec-1", AgentID: "agent-2", Price: 70}
	b2.Sign(privs[2])
	b1 := &a2a.TaskBid{AuctionID: "exec-1", AgentID: "agent-1", Price: 90}
	b1.Sign(privs[1])
	for _, b := range []*a2a.TaskBid{b2, b1} {
		cl := clients[2]
		if b.AgentID == "agent-1" {
			cl = clients[1]
		}
		cm := b.Commitment()
		if r := cl.call(t, request{Op: "commit", Auction: "exec-1", Agent: b.AgentID,
			Commit: base64.StdEncoding.EncodeToString(cm[:])}); !r.OK {
			t.Fatalf("commit %s: %s", b.AgentID, r.Error)
		}
	}
	if r := clients[2].call(t, request{Op: "reveal", Bid: b2}); !r.OK {
		t.Fatalf("reveal under reserve: %s", r.Error)
	}
	if r := clients[1].call(t, request{Op: "reveal", Bid: b1}); r.OK {
		t.Fatal("over-reserve reveal accepted")
	}
	r := clients[0].call(t, request{Op: "close", Auction: "exec-1"})
	if !r.OK || r.Result == nil || r.Result.WinnerID != "agent-2" || r.Result.ClearingPrice != 70 {
		t.Fatalf("close: %+v", r)
	}
	st := clients[0].call(t, request{Op: "status"})
	if !st.OK || st.Status == nil {
		t.Fatalf("status: %+v", st)
	}
	if len(st.Status.Negotiations) != 1 || len(st.Status.Negotiations[0].Chained) != 1 ||
		st.Status.Negotiations[0].Chained[0] != "exec-1" {
		t.Fatalf("negotiation = %+v", st.Status.Negotiations)
	}
	var ai *auction.AuctionInfo
	for i := range st.Status.Auctions {
		if st.Status.Auctions[i].ID == "exec-1" {
			ai = &st.Status.Auctions[i]
		}
	}
	if ai == nil || ai.Negotiation != "n1" || ai.Reserve == nil || *ai.Reserve != 80 {
		t.Fatalf("auction = %+v", ai)
	}
}
