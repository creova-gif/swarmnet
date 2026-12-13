// Package federation carries coordinator-to-coordinator state.
package federation

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"sort"
	"time"
)

// Snapshot is a coordinator's signed export of its reputation table,
// shared with peer coordinators in the same trust domain.
type Snapshot struct {
	CoordinatorID string
	TrustDomain   string
	At            time.Time
	Reputation    map[string]float64
	Signature     []byte
}

func (s *Snapshot) Canonical() []byte {
	b := append([]byte(s.CoordinatorID), '|')
	b = append(b, s.TrustDomain...)
	b = append(b, '|')
	var t [8]byte
	binary.LittleEndian.PutUint64(t[:], uint64(s.At.Unix()))
	b = append(b, t[:]...)
	agents := make([]string, 0, len(s.Reputation))
	for a := range s.Reputation {
		agents = append(agents, a)
	}
	sort.Strings(agents)
	for _, a := range agents {
		b = append(b, '|')
		b = append(b, a...)
		var f [8]byte
		binary.LittleEndian.PutUint64(f[:], math.Float64bits(s.Reputation[a]))
		b = append(b, f[:]...)
	}
	return b
}

func (s *Snapshot) Sign(priv ed25519.PrivateKey) {
	s.Signature = ed25519.Sign(priv, s.Canonical())
}

func (s *Snapshot) Verify(pub ed25519.PublicKey) bool {
	return len(pub) == ed25519.PublicKeySize &&
		ed25519.Verify(pub, s.Canonical(), s.Signature)
}

// Digest identifies a snapshot for dedup when gossiping.
func (s *Snapshot) Digest() [32]byte { return sha256.Sum256(s.Canonical()) }
