package auction

import (
	"errors"
	"time"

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

// Open declares an auction attributed to this session's identity; only that
// peer (or an admin) may later close it.
func (s *BoundSession) Open(auctionID, requiredCapability string) error {
	return s.c.openAuction(auctionID, requiredCapability, s.peer)
}

// OpenTTL is Open with a per-auction TTL override (0 = coordinator
// default): the auction expires if it is still open at the deadline.
func (s *BoundSession) OpenTTL(auctionID, requiredCapability string, ttl time.Duration) error {
	return s.c.openAuctionTTL(auctionID, requiredCapability, s.peer, ttl)
}

// Close settles an auction. Wire-opened auctions may only be closed by the
// identity that opened them or an authorized admin.
func (s *BoundSession) Close(auctionID string) (*a2a.ConsensusResult, error) {
	if !s.c.closeable(auctionID, s.peer) {
		return nil, ErrPeerMismatch
	}
	return s.c.Close(auctionID)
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

// Cancel retires an open auction without settlement — same opener/admin
// gate as Close.
func (s *BoundSession) Cancel(auctionID string) error {
	if !s.c.closeable(auctionID, s.peer) {
		return ErrPeerMismatch
	}
	return s.c.Cancel(auctionID)
}

// GrantPeer authorizes a federated peer coordinator identity at runtime —
// restricted to sessions bound to an admin (WithAdmins).
func (s *BoundSession) GrantPeer(spiffeID string) error {
	if !s.c.admins[s.peer] {
		return ErrNotAdmin
	}
	return s.c.GrantPeer(spiffeID)
}

// RevokePeer withdraws a federated peer's relay authorization at runtime —
// restricted to sessions bound to an admin (WithAdmins).
func (s *BoundSession) RevokePeer(spiffeID string) error {
	if !s.c.admins[s.peer] {
		return ErrNotAdmin
	}
	s.c.RevokePeer(spiffeID)
	return nil
}
