package auction

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

var (
	ErrNegNotOpen      = errors.New("auction: negotiation does not exist or is already closed")
	ErrNotParty        = errors.New("auction: identity is not a party to this negotiation")
	ErrNotYourTurn     = errors.New("auction: not this party's turn to offer")
	ErrBadOfferSig     = errors.New("auction: offer signature does not verify")
	ErrNoStandingOffer = errors.New("auction: no standing offer to accept")
	ErrNegExpired      = errors.New("auction: negotiation round limit reached")
)

// negState is the negotiation lifecycle: open → agreed | declined | expired.
type negState int

const (
	negOpen negState = iota
	negAgreed
	negDeclined
	negExpired
)

func (s negState) String() string {
	switch s {
	case negAgreed:
		return "agreed"
	case negDeclined:
		return "declined"
	case negExpired:
		return "expired"
	default:
		return "open"
	}
}

// negotiation is one bilateral offer/counter-offer session. Turn
// alternation is enforced: only the party on move may extend the standing
// offer; either party may walk away (decline) at any time.
type negotiation struct {
	id         string
	initiator  string    // agent ID
	responder  string    // agent ID
	peers      [2]string // SPIFFE IDs: [initiator, responder]
	capability string
	state      negState
	turn       int // index into peers — who may offer/accept next
	offers     int
	standing   *a2a.Offer
	agreement  *a2a.Agreement
}

// WithMaxNegRounds caps the number of signed offers per negotiation before
// it expires — a liveness bound so two agents cannot ping-pong forever.
// The default is 32.
func WithMaxNegRounds(n int) Option {
	return func(c *Coordinator) {
		if n > 0 {
			c.maxNegRounds = n
		}
	}
}

// OpenNegotiation declares a bilateral negotiation between initiator and
// responder over a capability. Both agents must be registered; the
// responder's card must advertise the capability (when non-empty).
// Re-opening a terminal negotiation starts fresh — mirroring auction
// reopen semantics (the prior rounds/agreement are dropped).
func (c *Coordinator) OpenNegotiation(id, initiator, responder, capability string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ic, ok := c.cards[initiator]
	if !ok {
		return ErrUnregistered
	}
	rc, ok := c.cards[responder]
	if !ok {
		return ErrUnregistered
	}
	if initiator == responder {
		return ErrBadSPIFFE
	}
	if capability != "" && !hasCapability(rc, capability) {
		return ErrMissingCapability
	}
	c.negotiations[id] = &negotiation{
		id:         id,
		initiator:  initiator,
		responder:  responder,
		peers:      [2]string{ic.SPIFFEID, rc.SPIFFEID},
		capability: capability,
	}
	c.Log.Append("neg-open", []byte(fmt.Sprintf("%s|%s|%s|%s", id, initiator, responder, capability)))
	return nil
}

// offer admits a signed offer into a negotiation on behalf of peer. The
// caller must be the party on move; the offer's round must match the
// negotiation's offer count so rounds can't be skipped or replayed.
func (c *Coordinator) offer(peer string, o *a2a.Offer) error {
	if o == nil {
		return ErrBadCard
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[o.NegotiationID]
	if !ok || n.state != negOpen {
		return ErrNegNotOpen
	}
	agent := n.initiator
	if n.turn == 1 {
		agent = n.responder
	}
	if peer != n.peers[n.turn] || o.AgentID != agent {
		return ErrNotYourTurn
	}
	card := c.cards[agent]
	if !o.Verify(&card) {
		c.penalize(agent)
		return ErrBadOfferSig
	}
	if o.Round != n.offers {
		return ErrNotYourTurn
	}
	if err := c.gate(agent); err != nil {
		return err
	}
	n.standing = o
	n.offers++
	n.turn = 1 - n.turn
	payload, _ := json.Marshal(o)
	c.Log.Append("neg-offer", payload)
	if n.offers >= c.maxNegRounds {
		n.state = negExpired
		n.standing = nil
		c.Log.Append("neg-expire", []byte(n.id))
		return ErrNegExpired
	}
	return nil
}

// accept settles a negotiation on the standing offer. Only the party on
// move may accept — the offer's author cannot accept their own proposal.
func (c *Coordinator) accept(peer, id string) (*a2a.Agreement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negOpen {
		return nil, ErrNegNotOpen
	}
	if peer != n.peers[0] && peer != n.peers[1] {
		return nil, ErrNotParty
	}
	if n.standing == nil {
		return nil, ErrNoStandingOffer
	}
	if peer != n.peers[n.turn] {
		return nil, ErrNotYourTurn
	}
	n.state = negAgreed
	n.agreement = &a2a.Agreement{
		NegotiationID: n.id,
		InitiatorID:   n.initiator,
		ResponderID:   n.responder,
		Capability:    n.capability,
		Price:         n.standing.Price,
		Terms:         n.standing.Terms,
		Rounds:        n.offers,
	}
	c.Log.Append("neg-accept", []byte(fmt.Sprintf("%s|%s", id, c.spiffes[peer])))
	return n.agreement, nil
}

// decline ends a negotiation with no agreement. Either party may walk
// away at any point while it is open.
func (c *Coordinator) decline(peer, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negOpen {
		return ErrNegNotOpen
	}
	if peer != n.peers[0] && peer != n.peers[1] {
		return ErrNotParty
	}
	n.state = negDeclined
	c.Log.Append("neg-decline", []byte(fmt.Sprintf("%s|%s", id, c.spiffes[peer])))
	return nil
}

// BoundSession negotiation ops — every op binds to the transport-attested
// SPIFFE identity, so only the two parties can act on their negotiation.

// OpenNegotiation opens a negotiation between this session's registered
// agent and the named counterparty.
func (s *BoundSession) OpenNegotiation(id, responderAgentID, capability string) error {
	initiator, ok := s.c.spiffes[s.peer]
	if !ok {
		return ErrUnregistered
	}
	return s.c.OpenNegotiation(id, initiator, responderAgentID, capability)
}

// Offer extends the negotiation with a signed offer — valid only on the
// caller's turn.
func (s *BoundSession) Offer(o *a2a.Offer) error {
	return s.c.offer(s.peer, o)
}

// Accept settles the negotiation on the standing offer.
func (s *BoundSession) Accept(id string) (*a2a.Agreement, error) {
	return s.c.accept(s.peer, id)
}

// Decline walks away from the negotiation with no agreement.
func (s *BoundSession) Decline(id string) error {
	return s.c.decline(s.peer, id)
}
