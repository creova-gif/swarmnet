package auction

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

var (
	ErrNegNotOpen      = errors.New("auction: negotiation does not exist or is already closed")
	ErrNotParty        = errors.New("auction: identity is not a party to this negotiation")
	ErrNotYourTurn     = errors.New("auction: not this party's turn to offer")
	ErrBadOfferSig     = errors.New("auction: offer signature does not verify")
	ErrBadAttestSig    = errors.New("auction: attestation signature does not verify")
	ErrBadFulfillSig   = errors.New("auction: fulfillment signature does not verify")
	ErrNoStandingOffer = errors.New("auction: no standing offer to accept")
	ErrNegExpired      = errors.New("auction: negotiation expired")
	ErrTooManyParties  = errors.New("auction: negotiation party count exceeds the cap")
)

// negState is the negotiation lifecycle:
// open → agreed → settled | disputed; open → declined | expired.
type negState int

const (
	negOpen negState = iota
	negAgreed
	negDeclined
	negExpired
	negSettled
	negDisputed
)

func (s negState) String() string {
	switch s {
	case negAgreed:
		return "agreed"
	case negDeclined:
		return "declined"
	case negExpired:
		return "expired"
	case negSettled:
		return "settled"
	case negDisputed:
		return "disputed"
	default:
		return "open"
	}
}

// negotiation is one offer/counter-offer session between two or more
// parties (ADR 0016). parties/agents are parallel: parties[i] is the
// slot's SPIFFE ID, agents[i] its bound agent ID ("" while a bare-SPIFFE
// slot is still pending). Offers are turn-gated round-robin; any
// non-author party may accept the standing offer, and `agreed` forms
// when every party has accepted — bilateral sessions are the n=2 case.
// Either party may walk away (decline) at any time.
type negotiation struct {
	id         string
	initiator  string   // agent ID — agents[0]
	agents     []string // agent IDs parallel to parties; "" = pending bind
	parties    []string // SPIFFE IDs; parties[0] = initiator
	capability string
	state      negState
	turn       int // index into parties — who may offer next
	offers     int
	standing   *a2a.Offer
	standingBy string          // SPIFFE of the standing offer's author
	accepts    map[string]bool // SPIFFEs that accepted the standing offer (author implicit)
	agreement  *a2a.Agreement
	attested   map[string]bool             // party SPIFFE -> execution attested
	attestSigs map[string]*a2a.Attestation // party SPIFFE -> signed attestation (portable proof)
	fulfill    []*a2a.Fulfillment          // signed deliverable anchors (ADR 0017)
	disputedBy string                      // party SPIFFE that raised the dispute
	disputeWhy string                      // contestation reason
	chained    []string                    // execution auctions spawned from the agreement (ADR 0018)
	deadline   int64                       // unix-nano expiry; 0 = never (WithNegTTL)
}

// partyIndex returns the slot of a SPIFFE ID, or -1.
func (n *negotiation) partyIndex(peer string) int {
	for i, p := range n.parties {
		if p == peer {
			return i
		}
	}
	return -1
}

// responder reports the first counterparty agent ID — the bilateral
// view retained for Status and Agreement back-compat.
func (n *negotiation) responder() string {
	if len(n.agents) > 1 {
		return n.agents[1]
	}
	return ""
}

// WithMaxNegRounds caps the number of signed offers per negotiation before
// it expires — a liveness bound so agents cannot ping-pong forever.
// The default is 32.
func WithMaxNegRounds(n int) Option {
	return func(c *Coordinator) {
		if n > 0 {
			c.maxNegRounds = n
		}
	}
}

// WithMaxNegParties caps counterparties per negotiation (initiator
// excluded) — a memory/evidence bound so a single neg-mopen can't grow a
// session's accept/attest surface unboundedly. The default is 8.
func WithMaxNegParties(n int) Option {
	return func(c *Coordinator) {
		if n > 0 {
			c.maxNegParties = n
		}
	}
}

// WithNegTTL sets a wall-clock time-to-live for negotiations: a live
// session (open or agreed) past its deadline expires on the next op
// touching it or on a SweepNegotiations pass — the bound covers both
// bargaining and pending settlement. 0 (default) disables TTL. The
// deadline is written into the neg-open audit record, so replay is
// deterministic.
func WithNegTTL(d time.Duration) Option {
	return func(c *Coordinator) { c.negTTL = d }
}

// WithMaxOpenNegotiations caps concurrent live negotiations — open or
// agreed sessions — mirroring WithMaxOpenAuctions so a burst of
// neg-open spam can't grow coordinator memory unboundedly. Terminal
// negotiations (declined, expired, settled, disputed) free their slot.
// 0 (default) = unlimited.
func WithMaxOpenNegotiations(n int) Option {
	return func(c *Coordinator) { c.maxOpenNeg = n }
}

// OpenNegotiation declares a bilateral negotiation between initiator and
// responder over a capability — the n=2 case of OpenNegotiationMulti.
// The initiator must be a locally registered agent ID. The responder may
// be a registered agent ID — its card must advertise the capability when
// non-empty — or a bare SPIFFE ID for a pending responder whose card
// arrives later (register op or neg-relay). A pending responder binds
// its agent identity on its first offer; the capability check runs at
// that point. Re-opening a terminal negotiation starts fresh — mirroring
// auction reopen semantics.
func (c *Coordinator) OpenNegotiation(id, initiator, responder, capability string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.openNegotiation(id, initiator, []string{responder}, capability, c.negTTL)
}

// OpenNegotiationTTL is OpenNegotiation with a per-negotiation TTL
// override (0 falls back to the coordinator default).
func (c *Coordinator) OpenNegotiationTTL(id, initiator, responder, capability string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.openNegotiation(id, initiator, []string{responder}, capability, ttl)
}

// OpenNegotiationMulti declares a negotiation between the initiator and
// 2 or more counterparties over a capability (ADR 0016). Each
// counterparty is a registered agent ID or a bare SPIFFE ID pending a
// card. Counterparty order fixes the round-robin offer order.
func (c *Coordinator) OpenNegotiationMulti(id, initiator string, responders []string, capability string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl == 0 {
		ttl = c.negTTL
	}
	return c.openNegotiation(id, initiator, responders, capability, ttl)
}

// openNegotiation resolves each counterparty as a registered agent or a
// bare SPIFFE ID and records the negotiation.
func (c *Coordinator) openNegotiation(id, initiator string, responders []string, capability string, ttl time.Duration) error {
	if existing, dup := c.negotiations[id]; dup && (existing.state == negOpen || existing.state == negAgreed) {
		return fmt.Errorf("negotiation: %s already open", id)
	}
	if len(responders) == 0 {
		return ErrBadSPIFFE
	}
	if c.maxNegParties > 0 && len(responders) > c.maxNegParties {
		return ErrTooManyParties
	}
	if c.maxOpenNeg > 0 {
		live := 0
		for _, n := range c.negotiations {
			if n.state == negOpen || n.state == negAgreed {
				live++
			}
		}
		if live >= c.maxOpenNeg {
			return ErrThrottle
		}
	}
	ic, ok := c.cards[initiator]
	if !ok {
		return ErrUnregistered
	}
	n := &negotiation{
		id:         id,
		initiator:  initiator,
		capability: capability,
		parties:    make([]string, 0, len(responders)+1),
		agents:     make([]string, 0, len(responders)+1),
	}
	n.parties = append(n.parties, ic.SPIFFEID)
	n.agents = append(n.agents, initiator)
	if ttl > 0 {
		n.deadline = time.Now().Add(ttl).UnixNano()
	}
	seen := map[string]bool{ic.SPIFFEID: true}
	for _, r := range responders {
		if rc, ok := c.cards[r]; ok {
			if r == initiator || seen[rc.SPIFFEID] {
				return ErrBadSPIFFE
			}
			if capability != "" && !hasCapability(rc, capability) {
				return ErrMissingCapability
			}
			seen[rc.SPIFFEID] = true
			n.agents = append(n.agents, r)
			n.parties = append(n.parties, rc.SPIFFEID)
		} else if a2a.ValidSPIFFE(r) {
			if seen[r] {
				return ErrBadSPIFFE
			}
			seen[r] = true
			n.agents = append(n.agents, "") // pending: binds on first offer
			n.parties = append(n.parties, r)
		} else {
			return ErrUnregistered
		}
	}
	c.negotiations[id] = n
	event := "neg-open"
	if len(responders) > 1 {
		event = "neg-mopen"
	}
	c.Log.Append(event, []byte(fmt.Sprintf("%s|%s|%s|%s|%d", id, initiator, joinComma(responders), capability, n.deadline)))
	return nil
}

func joinComma(ss []string) string {
	out := ss[0]
	for _, s := range ss[1:] {
		out += "," + s
	}
	return out
}

// touchExpire marks a live negotiation expired when its deadline has
// passed, logging neg-expire for replay. The deadline bounds the whole
// session: an open (bargaining) or agreed (pending settlement) session
// that reaches it lapses — agreed sessions hold coordinator resources
// and a -max-neg slot, so silent execution must expire too. Callers
// must hold c.mu.
func (c *Coordinator) touchExpire(n *negotiation) {
	if n != nil && (n.state == negOpen || n.state == negAgreed) && n.deadline != 0 && time.Now().UnixNano() > n.deadline {
		n.state = negExpired
		n.standing = nil
		c.Log.Append("neg-expire", []byte(n.id))
	}
}

// SweepNegotiations expires every live (open or agreed) negotiation past
// its deadline —
// the daemon calls this periodically so silent sessions retire without
// waiting for the next op to touch them. Returns the number expired.
func (c *Coordinator) SweepNegotiations() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, neg := range c.negotiations {
		if (neg.state == negOpen || neg.state == negAgreed) && neg.deadline != 0 && time.Now().UnixNano() > neg.deadline {
			neg.state = negExpired
			neg.standing = nil
			c.Log.Append("neg-expire", []byte(neg.id))
			n++
		}
	}
	return n
}

// offer admits a signed offer into a negotiation on behalf of peer. The
// caller must be the party on move; the offer's round must match the
// negotiation's offer count so rounds can't be skipped or replayed. A
// new standing offer resets acceptance to its author — countering is
// dissent by construction.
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
	c.touchExpire(n)
	if n.state != negOpen {
		return ErrNegExpired
	}
	if peer != n.parties[n.turn] {
		return ErrNotYourTurn
	}
	card, ok := c.cards[o.AgentID]
	if !ok {
		return ErrUnregistered
	}
	if card.SPIFFEID != peer || (n.agents[n.turn] != "" && o.AgentID != n.agents[n.turn]) {
		return ErrNotYourTurn
	}
	if !o.Verify(&card) {
		c.penalize(o.AgentID)
		return ErrBadOfferSig
	}
	if n.agents[n.turn] == "" {
		// Pending party binds its agent identity on its first offer.
		if n.capability != "" && !hasCapability(card, n.capability) {
			return ErrMissingCapability
		}
		n.agents[n.turn] = o.AgentID
	}
	if o.Round != n.offers {
		return ErrNotYourTurn
	}
	if err := c.gate(o.AgentID); err != nil {
		return err
	}
	n.standing = o
	n.standingBy = peer
	n.accepts = map[string]bool{peer: true}
	n.offers++
	n.turn = (n.turn + 1) % len(n.parties)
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

// accept records the calling party's consent to the standing offer. Any
// party except the offer's author may accept while it stands; the
// negotiation turns `agreed` once every party has accepted (ADR 0016).
// A nil agreement with nil error means the accept was recorded and the
// session still awaits other parties.
func (c *Coordinator) accept(peer, id string) (*a2a.Agreement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negOpen {
		return nil, ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state != negOpen {
		return nil, ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return nil, ErrNotParty
	}
	if n.standing == nil {
		return nil, ErrNoStandingOffer
	}
	if peer == n.standingBy {
		return nil, ErrNotYourTurn
	}
	if n.accepts == nil {
		n.accepts = map[string]bool{}
	}
	if n.accepts[peer] {
		return nil, nil // idempotent re-accept
	}
	n.accepts[peer] = true
	c.Log.Append("neg-accept", []byte(fmt.Sprintf("%s|%s", id, c.spiffes[peer])))
	if len(n.accepts) < len(n.parties) {
		return nil, nil
	}
	n.state = negAgreed
	n.agreement = &a2a.Agreement{
		NegotiationID: n.id,
		InitiatorID:   n.initiator,
		ResponderID:   n.responder(),
		Parties:       append([]string{}, n.agents...),
		Capability:    n.capability,
		Price:         n.standing.Price,
		Terms:         n.standing.Terms,
		Rounds:        n.offers,
	}
	return n.agreement, nil
}

// decline ends a negotiation with no agreement. Any party may walk
// away at any point while it is open.
func (c *Coordinator) decline(peer, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negOpen {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state != negOpen {
		return ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return ErrNotParty
	}
	n.state = negDeclined
	c.Log.Append("neg-decline", []byte(fmt.Sprintf("%s|%s", id, c.spiffes[peer])))
	return nil
}

// settle records the calling party's execution attestation for an agreed
// negotiation. The negotiation transitions agreed -> settled only once
// EVERY party has attested — lone attestations stay visible in
// status as evidence in a dispute (one side claims done, the other
// hasn't confirmed). Terminal: a settled negotiation accepts no further
// transitions. A signed Attestation (when supplied) is verified against
// the party's registered card — same binding as offers — and retained as
// portable third-party proof; unsigned session-bound attestations remain
// valid but are not portable.
func (c *Coordinator) settle(peer, id string, att *a2a.Attestation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negAgreed {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state != negAgreed {
		return ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return ErrNotParty
	}
	var sigHex string
	if att != nil {
		if att.NegotiationID != id || att.Peer != peer {
			return ErrBadAttestSig
		}
		card, ok := c.cards[c.spiffes[peer]]
		if !ok || !att.Verify(&card) {
			c.penalize(c.spiffes[peer])
			return ErrBadAttestSig
		}
		if n.attestSigs == nil {
			n.attestSigs = map[string]*a2a.Attestation{}
		}
		n.attestSigs[peer] = att
		sigHex = fmt.Sprintf("|%x", att.Signature)
	}
	if n.attested == nil {
		n.attested = map[string]bool{}
	}
	if n.attested[peer] {
		return nil // idempotent re-attestation
	}
	n.attested[peer] = true
	all := true
	for _, p := range n.parties {
		if !n.attested[p] {
			all = false
		}
	}
	if all {
		n.state = negSettled
	}
	c.Log.Append("neg-settle", []byte(fmt.Sprintf("%s|%s%s", id, peer, sigHex)))
	return nil
}

// dispute records a formal contestation of an agreed negotiation: any
// party may raise it (typically the one that attested execution and was
// burned, or the one being claimed against). The state flips to terminal
// "disputed" — existing attestations remain in the record as evidence.
// The reason rides the audit payload hex-encoded; resolution is out of
// scope (off-protocol, e.g. arbitration).
func (c *Coordinator) dispute(peer, id, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || n.state != negAgreed {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state != negAgreed {
		return ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return ErrNotParty
	}
	n.state = negDisputed
	n.disputedBy = peer
	n.disputeWhy = reason
	c.Log.Append("neg-dispute", []byte(fmt.Sprintf("%s|%s|%x", id, peer, reason)))
	return nil
}

// fulfill anchors a signed Fulfillment record to a negotiation that has
// reached agreement — the fulfillment bridge (ADR 0017). Records are
// evidence, not transitions: they attach on agreed, settled, and
// disputed deals precisely because contested settlements need proof
// most. The signature verifies against the fulfilling party's
// registered card; repeated records append successive deliverables.
func (c *Coordinator) fulfill(peer, id string, f *a2a.Fulfillment) error {
	if f == nil {
		return ErrBadCard
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || (n.state != negAgreed && n.state != negSettled && n.state != negDisputed) {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state == negExpired {
		return ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return ErrNotParty
	}
	if f.NegotiationID != id || f.Peer != peer {
		return ErrBadFulfillSig
	}
	card, ok := c.cards[c.spiffes[peer]]
	if !ok || !f.Verify(&card) {
		c.penalize(c.spiffes[peer])
		return ErrBadFulfillSig
	}
	n.fulfill = append(n.fulfill, f)
	c.Log.Append("neg-fulfill", []byte(fmt.Sprintf("%s|%s|%x|%x|%x", id, peer, f.Hash, f.URI, f.Signature)))
	return nil
}

// chain opens an execution auction bound to a post-agreement
// negotiation (ADR 0018). The auction inherits the agreement's
// capability and enforces the agreed price as a reserve ceiling —
// reveals above it are rejected (ErrBidOverReserve). The calling party
// becomes the auction opener; agreed and settled negotiations admit
// chaining, disputed/declined/expired/open do not. Successive chains
// spawn successive execution rounds.
func (c *Coordinator) chain(peer, id, auctionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[id]
	if !ok || (n.state != negAgreed && n.state != negSettled) {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state == negExpired {
		return ErrNegExpired
	}
	if n.partyIndex(peer) < 0 {
		return ErrNotParty
	}
	if n.agreement == nil {
		return ErrNegNotOpen
	}
	if err := c.openAuctionLocked(auctionID, n.agreement.Capability, peer, c.auctionTTL); err != nil {
		return err
	}
	c.reserves[auctionID] = n.agreement.Price
	c.chainedFrom[auctionID] = id
	n.chained = append(n.chained, auctionID)
	c.Log.Append("neg-chain", []byte(fmt.Sprintf("%s|%s|%s|%f", id, auctionID, peer, n.agreement.Price)))
	return nil
}

// BoundSession negotiation ops — every op binds to the transport-attested
// SPIFFE identity, so only the negotiation's parties can act on it.

// OpenNegotiation opens a bilateral negotiation between this session's
// registered agent and the named counterparty.
func (s *BoundSession) OpenNegotiation(id, responderAgentID, capability string) error {
	return s.OpenNegotiationTTL(id, responderAgentID, capability, 0)
}

// OpenNegotiationTTL opens with a per-negotiation TTL override.
func (s *BoundSession) OpenNegotiationTTL(id, responderAgentID, capability string, ttl time.Duration) error {
	return s.OpenNegotiationMulti(id, []string{responderAgentID}, capability, ttl)
}

// OpenNegotiationMulti opens a multi-party negotiation (ADR 0016):
// counterparties are agent IDs or bare SPIFFE IDs; order fixes the
// round-robin offer order.
func (s *BoundSession) OpenNegotiationMulti(id string, responders []string, capability string, ttl time.Duration) error {
	initiator, ok := s.c.spiffes[s.peer]
	if !ok {
		return ErrUnregistered
	}
	return s.c.OpenNegotiationMulti(id, initiator, responders, capability, ttl)
}

// Offer extends the negotiation with a signed offer — valid only on the
// caller's turn.
func (s *BoundSession) Offer(o *a2a.Offer) error {
	return s.c.offer(s.peer, o)
}

// Accept records consent to the standing offer. The returned agreement
// is non-nil once acceptance is unanimous — nil while the session still
// awaits other parties.
func (s *BoundSession) Accept(id string) (*a2a.Agreement, error) {
	return s.c.accept(s.peer, id)
}

// Decline walks away from the negotiation with no agreement.
func (s *BoundSession) Decline(id string) error {
	return s.c.decline(s.peer, id)
}

// Settle attests that this party has executed its side of the agreement.
// The negotiation settles once every party attests. Pass a signed
// Attestation for portable proof, or nil for a session-bound claim.
func (s *BoundSession) Settle(id string, att *a2a.Attestation) error {
	return s.c.settle(s.peer, id, att)
}

// Dispute formally contests an agreed negotiation — the disagreeing
// party's standing attestation (if any) stays in the record as evidence.
func (s *BoundSession) Dispute(id, reason string) error {
	return s.c.dispute(s.peer, id, reason)
}

// Fulfill anchors a signed deliverable record to a post-agreement
// negotiation — portable proof linking the deal to actual work.
func (s *BoundSession) Fulfill(id string, f *a2a.Fulfillment) error {
	return s.c.fulfill(s.peer, id, f)
}

// Chain opens an execution auction bound to this negotiation's
// agreement — capability inherited, agreed price enforced as the
// reserve ceiling, caller recorded as the auction opener (ADR 0018).
func (s *BoundSession) Chain(id, auctionID string) error {
	return s.c.chain(s.peer, id, auctionID)
}

// OutboundOffer validates an offer this session's agent wants forwarded
// to a negotiation hosted by another coordinator (host SPIFFE). The home
// coordinator verifies the signature against the registered card — the
// same identity binding as a direct offer — and returns the entry for
// the transport layer to relay. The local coordinator records no
// negotiation state; the audit event (`neg-out`) is trace evidence only
// and replays as a no-op.
func (s *BoundSession) OutboundOffer(host string, o *a2a.Offer) (NegOfferEntry, error) {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	agent, ok := s.c.spiffes[s.peer]
	if !ok {
		return NegOfferEntry{}, ErrUnregistered
	}
	card := s.c.cards[agent]
	if o == nil || o.AgentID != agent || !o.Verify(&card) {
		if o != nil && o.AgentID == agent {
			s.c.penalize(agent)
		}
		return NegOfferEntry{}, ErrBadOfferSig
	}
	if !a2a.ValidSPIFFE(host) {
		return NegOfferEntry{}, ErrBadSPIFFE
	}
	if err := s.c.gate(agent); err != nil {
		return NegOfferEntry{}, err
	}
	s.c.Log.Append("neg-out", []byte(fmt.Sprintf("%s|%s|%s|%s", s.peer, host, o.NegotiationID, o.AgentID)))
	return NegOfferEntry{Card: card, Offer: o}, nil
}

// NegOfferEntry carries a responder's signed offer plus its capability
// card between coordinators — the negotiation analogue of RelayEntry.
// The host re-verifies the card, the card↔offer binding, and the offer
// signature before admission; a peer can censor but never forge a move.
type NegOfferEntry struct {
	Card  a2a.CapabilityCard
	Offer *a2a.Offer
}

// RelayOffer admits a federated negotiation offer through an authorized
// peer session.
func (s *BoundSession) RelayOffer(e NegOfferEntry) error {
	if !s.c.relayPeers[s.peer] {
		return ErrNotPeer
	}
	return s.c.relayOffer(s.peer, e)
}

// relayOffer verifies and admits an offer relayed by a federated peer
// coordinator. The card must live in the peer's trust domain and must
// belong to the negotiation party currently on move; a pending party
// (opened toward a bare SPIFFE ID) binds its card+agent identity here.
// Relayed offers skip per-agent op throttling — peer volume is governed
// by peer trust, same as bid relay.
func (c *Coordinator) relayOffer(peer string, e NegOfferEntry) error {
	if !e.Card.Verify() {
		return ErrBadCard
	}
	if !a2a.ValidSPIFFE(e.Card.SPIFFEID) || trustDomainOf(e.Card.SPIFFEID) != trustDomainOf(peer) {
		return ErrBadSPIFFE
	}
	if e.Offer == nil || e.Offer.AgentID != e.Card.AgentID || !e.Offer.Verify(&e.Card) {
		return ErrBadOfferSig
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.negotiations[e.Offer.NegotiationID]
	if !ok || n.state != negOpen {
		return ErrNegNotOpen
	}
	c.touchExpire(n)
	if n.state != negOpen {
		return ErrNegExpired
	}
	if e.Card.SPIFFEID != n.parties[n.turn] || (n.agents[n.turn] != "" && e.Offer.AgentID != n.agents[n.turn]) {
		return ErrNotYourTurn
	}
	if _, known := c.cards[e.Card.AgentID]; !known {
		if owner, dup := c.spiffes[e.Card.SPIFFEID]; dup && owner != e.Card.AgentID {
			return ErrBadSPIFFE
		}
		c.cards[e.Card.AgentID] = e.Card
		c.spiffes[e.Card.SPIFFEID] = e.Card.AgentID
		payload, _ := json.Marshal(e.Card)
		c.Log.Append("register", payload)
	}
	if n.agents[n.turn] == "" {
		if n.capability != "" && !hasCapability(e.Card, n.capability) {
			return ErrMissingCapability
		}
		n.agents[n.turn] = e.Offer.AgentID
	}
	if e.Offer.Round != n.offers {
		return ErrNotYourTurn
	}
	o := e.Offer
	n.standing = o
	n.standingBy = e.Card.SPIFFEID
	n.accepts = map[string]bool{e.Card.SPIFFEID: true}
	n.offers++
	n.turn = (n.turn + 1) % len(n.parties)
	c.relayCount[peer]++
	payload, _ := json.Marshal(o)
	c.Log.Append("neg-relay", []byte(fmt.Sprintf("%s|%s|%s", peer, o.NegotiationID, o.AgentID)))
	c.Log.Append("neg-offer", payload)
	if n.offers >= c.maxNegRounds {
		n.state = negExpired
		n.standing = nil
		c.Log.Append("neg-expire", []byte(n.id))
		return ErrNegExpired
	}
	return nil
}
