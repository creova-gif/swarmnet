package federation

import (
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

func TestPeerSet(t *testing.T) {
	s := NewPeerSet("spiffe://org-a/coord-a")

	if !s.Add("spiffe://org-b/coord-b@127.0.0.1:8444") {
		t.Fatal("valid spec rejected")
	}
	if s.Add("spiffe://org-b/coord-b@127.0.0.1:9999") {
		t.Fatal("duplicate SPIFFE accepted")
	}
	if s.Add("spiffe://org-a/coord-a@127.0.0.1:1") {
		t.Fatal("self accepted")
	}
	for _, bad := range []string{
		"not-spiffe@127.0.0.1:1",
		"spiffe://org-c/coord-c@",
		"spiffe://org-c/coord-c",
		"no-at-sign",
		"",
	} {
		if s.Add(bad) {
			t.Fatalf("malformed spec accepted: %q", bad)
		}
	}
	got := s.List()
	if len(got) != 1 || got[0] != "spiffe://org-b/coord-b@127.0.0.1:8444" {
		t.Fatalf("list = %v", got)
	}

	if n := s.Merge([]string{"spiffe://org-c/c@x", "spiffe://org-d/d@y", "spiffe://org-b/coord-b@z"}); n != 2 {
		t.Fatalf("merge added %d, want 2", n)
	}
}

func TestPeerSetCap(t *testing.T) {
	s := NewPeerSet("spiffe://org-a/coord-a")
	added := 0
	for i := 0; i < MaxPeerSet+64; i++ {
		if s.Add(fmt.Sprintf("spiffe://org-x/c%d@127.0.0.1:1", i)) {
			added++
		}
	}
	if added != MaxPeerSet || len(s.List()) != MaxPeerSet {
		t.Fatalf("set grew to %d, cap is %d", len(s.List()), MaxPeerSet)
	}
}

func TestPeerListHandler(t *testing.T) {
	coord := auction.NewCoordinator(audit.New(),
		auction.WithFederatedPeers("spiffe://org-b/coord-b"))
	set := NewPeerSet("spiffe://org-a/coord-a")
	set.Add("spiffe://org-c/coord-c@127.0.0.1:8446")

	h := PeerListHandler(coord.IsPeer, set)

	specs, err := h("spiffe://org-b/coord-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0] != "spiffe://org-c/coord-c@127.0.0.1:8446" {
		t.Fatalf("peers = %v", specs)
	}

	if _, err := h("spiffe://org-a/agent-0"); !errors.Is(err, auction.ErrNotPeer) {
		t.Fatalf("unauthorized query: %v, want ErrNotPeer", err)
	}
}

// Discovery over the wire: B advertises C to authorized peer A; A merges it
// as an outbound target while skipping its own identity. An ordinary agent
// gets ErrNotPeer — topology is coordinator-to-coordinator only.
func TestPeerDiscoveryOverMTLS(t *testing.T) {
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

	// Coordinator B advertises A and C; only A is authorized to ask.
	coordB := auction.NewCoordinator(audit.New(),
		auction.WithFederatedPeers("spiffe://org-a/coord-a"))
	srvB := transport.NewServer(coordB, ca.Pool, certOf("spiffe://org-b/coord-b", "swarmnet.test"))
	setB := NewPeerSet("spiffe://org-b/coord-b")
	setB.Add("spiffe://org-a/coord-a@127.0.0.1:8443")
	setB.Add("spiffe://org-c/coord-c@127.0.0.1:8446")
	srvB.PeersHandler = PeerListHandler(coordB.IsPeer, setB)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvB.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srvB.Serve(ln)

	dial := func(spiffe string) *transport.Client {
		cl, err := transport.Dial(ln.Addr().String(),
			transport.ClientConfig(ca.Pool, certOf(spiffe, ""), "swarmnet.test"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.CloseConn() })
		return cl
	}

	// The endpoint presents B's SVID; pinning any other identity fails.
	if _, err := transport.DialExpect(ln.Addr().String(), "spiffe://org-z/wrong",
		transport.ClientConfig(ca.Pool, certOf("spiffe://org-a/coord-a", ""), "swarmnet.test")); err == nil {
		t.Fatal("DialExpect accepted wrong server SVID")
	}

	peerA := dial("spiffe://org-a/coord-a")
	specs, err := peerA.Peers()
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 2 {
		t.Fatalf("peers = %v, want 2", specs)
	}
	setA := NewPeerSet("spiffe://org-a/coord-a")
	if n := setA.Merge(specs); n != 1 {
		t.Fatalf("discovered %d peers, want 1 (self skipped)", n)
	}
	if got := setA.List(); len(got) != 1 || got[0] != "spiffe://org-c/coord-c@127.0.0.1:8446" {
		t.Fatalf("discovered set = %v", got)
	}

	// An ordinary agent identity cannot read the topology.
	stranger := dial("spiffe://org-a/agent-9")
	if _, err := stranger.Peers(); err == nil {
		t.Fatal("peers query from unauthorized identity accepted")
	}
}

// Rotation over the wire: an admin grants and revokes a federated peer at
// runtime; a non-admin identity is refused with ErrNotAdmin.
func TestPeerRotationOverMTLS(t *testing.T) {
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

	coord := auction.NewCoordinator(audit.New(),
		auction.WithAdmins("spiffe://swarmnet/ops"))
	srv := transport.NewServer(coord, ca.Pool, certOf("spiffe://org-a/coord-a", "swarmnet.test"))

	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)

	dial := func(spiffe string) *transport.Client {
		cl, err := transport.Dial(ln.Addr().String(),
			transport.ClientConfig(ca.Pool, certOf(spiffe, ""), "swarmnet.test"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.CloseConn() })
		return cl
	}

	peerB := "spiffe://org-b/coord-b"
	admin := dial("spiffe://swarmnet/ops")
	if err := admin.GrantPeer(peerB); err != nil {
		t.Fatal(err)
	}
	if !coord.IsPeer(peerB) {
		t.Fatal("wire grant did not authorize peer")
	}
	if err := admin.RevokePeer(peerB); err != nil {
		t.Fatal(err)
	}
	if coord.IsPeer(peerB) {
		t.Fatal("wire revoke left peer authorized")
	}

	// A non-admin identity cannot rotate the allowlist. Wire errors arrive
	// as plain strings, so match the sentinel's message.
	stranger := dial("spiffe://org-b/coord-b")
	err = stranger.GrantPeer(peerB)
	if err == nil || !strings.Contains(err.Error(), "not an authorized admin") {
		t.Fatalf("non-admin grant: %v, want ErrNotAdmin", err)
	}
}
