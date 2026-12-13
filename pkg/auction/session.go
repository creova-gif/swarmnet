package auction

import (
	"errors"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

var ErrPeerMismatch = errors.New("auction: transport peer identity does not match claimed identity")

// BoundSession binds coordinator operations to one transport-authenticated
// SPIFFE identity. In production the peer ID comes from the mTLS SVID's URI
// SAN; the binding contract is enforced here regardless of how the peer ID
// was attested.
type BoundSession struct {
	c    *Coordinator
	peer string
}

// Session returns a coordinator view bound to a transport-authenticated peer
// identity. Every claim made through the session must match that identity.
func (c *Coordinator) Session(peerSPIFFE string) *BoundSession {
	return &BoundSession{c: c, peer: peerSPIFFE}
}

func (c *Coordinator) peerOf(agentID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	card, ok := c.cards[agentID]
	return card.SPIFFEID, ok
}

// Register rejects cards whose SPIFFE ID does not match the session's
// transport-authenticated peer identity.
func (s *BoundSession) Register(card a2a.CapabilityCard) error {
	if card.SPIFFEID != s.peer {
		return ErrPeerMismatch
	}
	return s.c.Register(card)
}

func (s *BoundSession) Commit(auctionID, agentID string, commit [32]byte) error {
	peer, ok := s.c.peerOf(agentID)
	if !ok {
		return ErrUnregistered
	}
	if peer != s.peer {
		return ErrPeerMismatch
	}
	return s.c.Commit(auctionID, agentID, commit)
}

func (s *BoundSession) Reveal(bid *a2a.TaskBid) error {
	peer, ok := s.c.peerOf(bid.AgentID)
	if !ok {
		return ErrUnregistered
	}
	if peer != s.peer {
		return ErrPeerMismatch
	}
	return s.c.Reveal(bid)
}
