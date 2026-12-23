package federation

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

// MaxPeerSet bounds the advertised/discovered federation target set so a
// hostile peer cannot grow it into a dial storm.
const MaxPeerSet = 256

// PeerSet tracks the coordinators this daemon federates with: statically
// configured seeds plus targets discovered by gossiping the "peers" op.
// Discovery widens the outbound dial set only — inbound relay and peer-list
// authorization is operator-controlled (auction.WithFederatedPeers) and is
// never implied by discovery, so a compromised peer cannot mint trust for
// third parties.
type PeerSet struct {
	mu    sync.Mutex
	self  string
	peers map[string]string // peer SPIFFE ID -> dial address
}

// NewPeerSet returns an empty set bound to the local coordinator's SPIFFE
// ID so self-advertisements are ignored.
func NewPeerSet(self string) *PeerSet {
	return &PeerSet{self: self, peers: map[string]string{}}
}

// Add records one "spiffe@addr" target. It reports false for malformed
// specs, the local identity, duplicates, or a full set.
func (s *PeerSet) Add(spec string) bool {
	id, addr, ok := strings.Cut(strings.TrimSpace(spec), "@")
	if !ok || addr == "" || !a2a.ValidSPIFFE(id) {
		return false
	}
	if id == s.self {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.peers[id]; dup || len(s.peers) >= MaxPeerSet {
		return false
	}
	s.peers[id] = addr
	return true
}

// Merge adds every valid "spiffe@addr" spec and returns how many were new.
func (s *PeerSet) Merge(specs []string) int {
	n := 0
	for _, spec := range specs {
		if s.Add(spec) {
			n++
		}
	}
	return n
}

// List returns the set as sorted "spiffe@addr" strings — both the
// advertised view served to authorized peers and the dial list for the
// federation loop.
func (s *PeerSet) List() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.peers))
	for id, addr := range s.peers {
		out = append(out, id+"@"+addr)
	}
	sort.Strings(out)
	return out
}

// AddrOf resolves a peer coordinator SPIFFE ID to its dial address.
func (s *PeerSet) AddrOf(spiffeID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	addr, ok := s.peers[spiffeID]
	return addr, ok
}

// PeerListHandler returns a transport.Server.PeersHandler that serves the
// advertised peer set only to identities authorized as federated peers —
// the same allowlist that gates the relay op. Network topology is shared
// coordinator-to-coordinator, never with ordinary agents.
func PeerListHandler(authorized func(spiffeID string) bool, set *PeerSet) func(peer string) ([]string, error) {
	return func(peer string) ([]string, error) {
		if !authorized(peer) {
			return nil, fmt.Errorf("%w: %s", auction.ErrNotPeer, peer)
		}
		return set.List(), nil
	}
}
