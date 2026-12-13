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
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/auction"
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
	ca, caPriv, pool := newCA(t)
	serverCert := svid(t, ca, caPriv, "spiffe://swarmnet/coordinator", "swarmnet.test")

	coord := auction.NewCoordinator(audit.New())
	srv := NewServer(coord, pool, serverCert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerConfig(pool, serverCert))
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
		cert := svid(t, ca, caPriv, spiffe, "")
		clients[i] = dialServer(t, pool, cert, addr)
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
