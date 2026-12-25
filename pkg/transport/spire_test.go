package transport

import (
	"context"
	"crypto/tls"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// SPIRESource construction validates the socket path eagerly — a
// missing agent fails fast rather than at first handshake.
func TestSPIRESourceBadSocket(t *testing.T) {
	if _, err := NewSPIRESource(context.Background(), ""); err == nil {
		t.Fatal("empty socket: want error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := NewSPIRESource(ctx, "/nonexistent/swarmnet-test.sock"); err == nil {
		t.Fatal("missing agent: want error")
	}
}

// NewServerTLS is the seam SPIRE configs plug into: a caller-built
// *tls.Config must drive serving identically to NewServer's static
// construction. Proven here over a real socket with a DevCA config —
// SPIRESource.ServerTLSConfig produces the same shape.
func TestNewServerTLSConfigInjection(t *testing.T) {
	ca := newCA(t)
	coord := auction.NewCoordinator(audit.New())
	srv := NewServerTLS(coord, ServerConfig(ca.Pool,
		svid(t, ca, "spiffe://swarmnet/coordinator", "swarmnet.test")))

	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)

	cl, err := DialExpect(ln.Addr().String(), "spiffe://swarmnet/coordinator",
		ClientConfig(ca.Pool, svid(t, ca, "spiffe://swarmnet/agent-x", ""), "swarmnet.test"))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.CloseConn()
	if _, err := cl.Status(); err != nil {
		t.Fatal(err)
	}
}
