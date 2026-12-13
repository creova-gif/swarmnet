package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

var serial int64

func newCA(t *testing.T) (*x509.Certificate, ed25519.PrivateKey, *x509.CertPool) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "swarmnet-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return ca, priv, pool
}

func svid(t *testing.T, ca *x509.Certificate, caPriv ed25519.PrivateKey, spiffe, dns string) tls.Certificate {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial++
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     []string{dns},
	}
	if spiffe != "" {
		u, err := url.Parse(spiffe)
		if err != nil {
			t.Fatal(err)
		}
		tmpl.URIs = []*url.URL{u}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, pub, caPriv)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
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
	ca, caPriv, pool := newCA(t)
	serverCert := svid(t, ca, caPriv, "spiffe://swarmnet/coordinator", "swarmnet.test")
	clientCert := svid(t, ca, caPriv, "spiffe://swarmnet/agent-00", "")

	server, _ := dial(t, ServerConfig(pool, serverCert), ClientConfig(pool, clientCert, "swarmnet.test"))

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
	ca, caPriv, pool := newCA(t)
	serverCert := svid(t, ca, caPriv, "spiffe://swarmnet/coordinator", "swarmnet.test")
	plainCert := svid(t, ca, caPriv, "", "") // no SPIFFE URI SAN

	server, _ := dial(t, ServerConfig(pool, serverCert), ClientConfig(pool, plainCert, "swarmnet.test"))
	coord := auction.NewCoordinator(audit.New())
	if _, err := Session(coord, server); err != ErrNoSVID {
		t.Fatalf("session without SVID: %v, want ErrNoSVID", err)
	}
}
