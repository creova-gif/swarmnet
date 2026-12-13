package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net/url"
	"sync/atomic"
	"time"
)

// DevCA is an in-process ed25519 CA for local development and tests.
// Production deployments MUST issue SVIDs through a real authority such as
// SPIRE — DevCA keys are unrotated and unscoped.
type DevCA struct {
	Cert   *x509.Certificate
	Key    ed25519.PrivateKey
	Pool   *x509.CertPool
	serial int64
}

func NewDevCA() (*DevCA, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "swarmnet-dev-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &DevCA{Cert: cert, Key: priv, Pool: pool}, nil
}

// Issue mints a leaf SVID carrying spiffeID as a URI SAN plus optional DNS
// SANs (needed for the server side's ServerName check).
func (d *DevCA) Issue(spiffeID string, dnsNames ...string) (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(atomic.AddInt64(&d.serial, 1) + 1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     dnsNames,
	}
	if spiffeID != "" {
		u, err := url.Parse(spiffeID)
		if err != nil {
			return tls.Certificate{}, err
		}
		tmpl.URIs = []*url.URL{u}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, d.Cert, pub, d.Key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}

// CertPEM returns the CA certificate PEM clients need to trust the server.
func (d *DevCA) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d.Cert.Raw})
}

// KeyPEM returns the CA private key PEM. Dev only: whoever holds it can
// mint arbitrary SVIDs, so it must never leave the local machine.
func (d *DevCA) KeyPEM() ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(d.Key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// LoadDevCA reconstructs a DevCA from its cert and key PEMs, so dev clients
// can self-issue SVIDs against a running dev-mode coordinator.
func LoadDevCA(certPEM, keyPEM []byte) (*DevCA, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil {
		return nil, errors.New("transport: bad CA cert PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, err
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return nil, errors.New("transport: bad CA key PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("transport: CA key is not ed25519")
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &DevCA{Cert: cert, Key: priv, Pool: pool}, nil
}
