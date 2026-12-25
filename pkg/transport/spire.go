package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/workloadapi"
)

// SPIRESource adapts a running SPIRE agent's workload API to the
// transport's tls.Config contract. The X509Source keeps the workload's
// SVID and trust bundles current under SPIRE's rotation schedule, so
// both client and server handshakes always present the freshest SVID —
// the production issuance path DevCA documents as required.
//
// The source is a background client of the agent's unix socket; callers
// must Close it on shutdown.
type SPIRESource struct {
	src *workloadapi.X509Source
}

// NewSPIRESource connects to the SPIRE agent at socketPath (e.g.
// /tmp/spire-agent/public/api.sock) and fetches the first SVID before
// returning — a missing agent or unsatisfied registration entry fails
// fast rather than at first handshake.
func NewSPIRESource(ctx context.Context, socketPath string) (*SPIRESource, error) {
	if socketPath == "" {
		return nil, errors.New("transport: SPIRE socket path required")
	}
	fetch, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	src, err := workloadapi.NewX509Source(fetch,
		workloadapi.WithClientOptions(
			workloadapi.WithAddr("unix://"+socketPath),
			workloadapi.WithLogger(loggerNoop{}),
		))
	if err != nil {
		return nil, fmt.Errorf("transport: SPIRE workload API at %s: %w", socketPath, err)
	}
	s := &SPIRESource{src: src}
	if _, err := s.SPIFFEID(); err != nil {
		src.Close()
		return nil, err
	}
	return s, nil
}

// SPIFFEID returns the workload identity SPIRE issued — the SPIFFE ID
// of the current SVID, which callers should prefer over flag-provided
// identities.
func (s *SPIRESource) SPIFFEID() (string, error) {
	svid, err := s.src.GetX509SVID()
	if err != nil {
		return "", fmt.Errorf("transport: SPIRE SVID fetch: %w", err)
	}
	return svid.ID.String(), nil
}

// ServerTLSConfig returns an mTLS server config requiring client SVIDs
// from any trust domain in the agent's bundles — the SPIRE-backed
// counterpart of ServerConfig. Cert presentation and bundle roots are
// served from the live source, so rotation applies per handshake.
func (s *SPIRESource) ServerTLSConfig() *tls.Config {
	cfg := tlsconfig.MTLSServerConfig(s.src, s.src, tlsconfig.AuthorizeAny())
	cfg.MinVersion = tls.VersionTLS13
	return cfg
}

// ClientTLSConfig returns an mTLS client config presenting the
// workload SVID and verifying the server against the agent's bundles —
// the SPIRE-backed counterpart of ClientConfig. Peer SPIFFE pinning
// still happens post-handshake via DialExpect.
func (s *SPIRESource) ClientTLSConfig() *tls.Config {
	cfg := tlsconfig.MTLSClientConfig(s.src, s.src, tlsconfig.AuthorizeAny())
	cfg.MinVersion = tls.VersionTLS13
	return cfg
}

// ClientTLSConfigFor returns a client config that additionally
// authorizes only the named server SPIFFE ID during the handshake —
// stricter than ClientTLSConfig + DialExpect's post-check because a
// mismatched SVID fails the handshake itself.
func (s *SPIRESource) ClientTLSConfigFor(expectedSPIFFE string) (*tls.Config, error) {
	id, err := spiffeid.FromString(expectedSPIFFE)
	if err != nil {
		return nil, fmt.Errorf("transport: expected peer SPIFFE ID: %w", err)
	}
	cfg := tlsconfig.MTLSClientConfig(s.src, s.src, tlsconfig.AuthorizeID(id))
	cfg.MinVersion = tls.VersionTLS13
	return cfg, nil
}

// Close stops the rotation watch and releases the workload API client.
func (s *SPIRESource) Close() error { return s.src.Close() }

// loggerNoop silences the workloadapi client's default logger — daemon
// startup already reports SPIRE connection failures with context.
type loggerNoop struct{}

func (loggerNoop) Debugf(string, ...interface{}) {}
func (loggerNoop) Infof(string, ...interface{})  {}
func (loggerNoop) Warnf(string, ...interface{})  {}
func (loggerNoop) Errorf(string, ...interface{}) {}
