package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"net"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func newCA(t *testing.T) *DevCA {
	t.Helper()
	ca, err := NewDevCA()
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

func svid(t *testing.T, ca *DevCA, spiffe, dns string) tls.Certificate {
	t.Helper()
	var dnsNames []string
	if dns != "" {
		dnsNames = []string{dns}
	}
	cert, err := ca.Issue(spiffe, dnsNames...)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func dial(t *testing.T, serverCfg, clientCfg *tls.Config) (*tls.Conn, *tls.Conn) {
	t.Helper()
	cp, sp := net.Pipe()
	server := tls.Server(sp, serverCfg)
	client := tls.Client(cp, clientCfg)
	errCh := make(chan error, 1)
	go func() { errCh <- client.Handshake() }()
	if err := server.Handshake(); err != nil {
		t.Fatalf("server handshake: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	t.Cleanup(func() { client.Close(); server.Close() })
	return server, client
}

func TestMTLSSessionBinding(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")
	clientCert := svid(t, ca, "spiffe://swarmnet/agent-00", "")

	server, _ := dial(t, ServerConfig(ca.Pool, serverCert), ClientConfig(ca.Pool, clientCert, "swarmnet.test"))

	coord := auction.NewCoordinator(audit.New())
	sess, err := Session(coord, server)
	if err != nil {
		t.Fatal(err)
	}

	// A card matching the SVID registers; a card claiming another identity fails.
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	good := a2a.CapabilityCard{AgentID: "agent-00", SPIFFEID: "spiffe://swarmnet/agent-00", Capabilities: []string{"bid"}}
	good.Sign(priv)
	if err := sess.Register(good); err != nil {
		t.Fatal(err)
	}
	bad := a2a.CapabilityCard{AgentID: "agent-00", SPIFFEID: "spiffe://swarmnet/agent-99", Capabilities: []string{"bid"}}
	bad.Sign(priv)
	if err := sess.Register(bad); err != auction.ErrPeerMismatch {
		t.Fatalf("register mismatch: %v, want ErrPeerMismatch", err)
	}
}

func TestNoSVIDRejected(t *testing.T) {
	ca := newCA(t)
	serverCert := svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")
	plainCert := svid(t, ca, "", "") // no SPIFFE URI SAN

	server, _ := dial(t, ServerConfig(ca.Pool, serverCert), ClientConfig(ca.Pool, plainCert, "swarmnet.test"))
	coord := auction.NewCoordinator(audit.New())
	if _, err := Session(coord, server); err != ErrNoSVID {
		t.Fatalf("session without SVID: %v, want ErrNoSVID", err)
	}
}
