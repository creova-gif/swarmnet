// Package transport binds the auction protocol to authenticated connections.
package transport

import (
	"crypto/tls"
	"crypto/x509"
	"errors"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

var (
	ErrNoSVID  = errors.New("transport: peer certificate carries no SPIFFE URI SAN")
	ErrBadSVID = errors.New("transport: peer SPIFFE ID failed validation")
)

// PeerSPIFFE extracts the SPIFFE ID from the verified peer certificate
// presented during an mTLS handshake.
func PeerSPIFFE(state tls.ConnectionState) (string, error) {
	if len(state.PeerCertificates) == 0 {
		return "", ErrNoSVID
	}
	for _, u := range state.PeerCertificates[0].URIs {
		if u.Scheme == "spiffe" {
			if !a2a.ValidSPIFFE(u.String()) {
				return "", ErrBadSVID
			}
			return u.String(), nil
		}
	}
	return "", ErrNoSVID
}

// ServerConfig returns an mTLS config requiring client SVIDs rooted in ca.
func ServerConfig(ca *x509.CertPool, cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientCAs:    ca,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS13,
	}
}

// ClientConfig returns an mTLS client config presenting cert to servers
// rooted in ca.
func ClientConfig(ca *x509.CertPool, cert tls.Certificate, serverName string) *tls.Config {
	return &tls.Config{
		RootCAs:      ca,
		Certificates: []tls.Certificate{cert},
		ServerName:   serverName,
		MinVersion:   tls.VersionTLS13,
	}
}

// Session authenticates the peer of an established mTLS connection and
// returns a coordinator session bound to the peer's SVID SPIFFE ID.
func Session(c *auction.Coordinator, conn *tls.Conn) (*auction.BoundSession, error) {
	if err := conn.Handshake(); err != nil {
		return nil, err
	}
	id, err := PeerSPIFFE(conn.ConnectionState())
	if err != nil {
		return nil, err
	}
	return c.Session(id), nil
}
