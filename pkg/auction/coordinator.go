package auction

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

var (
	ErrUnregistered      = errors.New("auction: agent not registered")
	ErrBadCard           = errors.New("auction: capability card signature invalid")
	ErrBadSPIFFE         = errors.New("auction: invalid or duplicate SPIFFE ID")
	ErrBadBidSig         = errors.New("auction: bid signature invalid")
	ErrCommitMismatch    = errors.New("auction: reveal does not match commitment")
	ErrNoBids            = errors.New("auction: no valid bids")
	ErrAuctionNotOpen    = errors.New("auction: unknown or unopened auction")
	ErrAuctionClosed     = errors.New("auction: auction already closed")
	ErrDuplicateCommit   = errors.New("auction: duplicate commitment")
	ErrDuplicateReveal   = errors.New("auction: duplicate reveal")
	ErrMissingCapability = errors.New("auction: agent lacks required capability")
	ErrThrottle          = errors.New("auction: throttle limit exceeded")
	ErrRateLimited       = errors.New("auction: agent rate limit exceeded")
	ErrReputation        = errors.New("auction: agent reputation below threshold")
	ErrNotAdmin          = errors.New("auction: identity is not an authorized admin")
	ErrAuctionExpired    = errors.New("auction: auction deadline passed")
	ErrBidOverReserve    = errors.New("auction: bid exceeds the chained agreement's reserve price")
)

type Coordinator struct {
	mu         sync.Mutex
	Log        *audit.Log
	cards      map[string]a2a.CapabilityCard
	spiffes    map[string]string // SPIFFE ID -> agent ID (uniqueness)
	open       map[string]string // auctionID -> required capability
	closed     map[string]bool
	expired    map[string]bool  // retired by deadline (distinct from never-opened)
	deadlines  map[string]int64 // auctionID -> unix-nano expiry; 0/absent = never
	commits    map[string]map[string][32]byte
	reveals    map[string]map[string]*a2a.TaskBid
	results    map[string]*a2a.ConsensusResult // settled outcomes, keyed by auctionID
	maxBids    int                             // per-auction bidder cap, 0 = unlimited
	maxOpen    int                             // concurrent open auction cap, 0 = unlimited
	maxOpenNeg int                             // concurrent live negotiation cap, 0 = unlimited
	maxAgents  int                             // registered agent cap, 0 = unlimited

	rateOps    int // per-agent op limit within rateWindow, 0 = unlimited
	rateWindow time.Duration
	opLog      map[string][]time.Time
	now        func() time.Time

	rep        map[string]float64 // per-agent trust score in (0,1], default 1
	repPenalty float64            // score subtracted per protocol violation
	repRecover float64            // score restored per admitted clean op
	repMin     float64            // score below this rejects the agent outright

	trustDomain string // if set, only this SPIFFE trust domain may participate

	relayPeers map[string]bool // federated peer coordinator SPIFFE IDs
	relayCount map[string]int  // relayed entries admitted, per peer SPIFFE
	repMerges  int             // reputation snapshots merged

	negotiations  map[string]*negotiation // bilateral offer/counter-offer sessions
	maxNegRounds  int                     // offer cap per negotiation (WithMaxNegRounds)
	maxNegParties int                     // counterparty cap per negotiation (WithMaxNegParties)
	negTTL        time.Duration           // per-negotiation time-to-live, 0 = never (WithNegTTL)
	auctionTTL    time.Duration           // per-auction time-to-live, 0 = never (WithAuctionTTL)
	openers       map[string]string       // auctionID → SPIFFE ID that opened it ("" = unbound/in-process)
	admins        map[string]bool         // SPIFFE IDs allowed to close any auction
	reserves      map[string]float64      // auctionID → reserve ceiling from a chained agreement (ADR 0018)
	chainedFrom   map[string]string       // auctionID → source negotiation ID (ADR 0018)
}

type Option func(*Coordinator)

func WithMaxBidsPerAuction(n int) Option {
	return func(c *Coordinator) { c.maxBids = n }
}

func WithMaxOpenAuctions(n int) Option {
	return func(c *Coordinator) { c.maxOpen = n }
}

// WithMaxAgents caps the number of registered agents — a memory bound
// against register-flooding with freshly minted SPIFFE identities, which
// the per-agent rate limit can't catch (each new identity gets a fresh
// budget). Re-registering an existing agent is an update, not a new
// slot. 0 (default) = unlimited.
func WithMaxAgents(n int) Option {
	return func(c *Coordinator) { c.maxAgents = n }
}

// WithRateLimit caps an agent's commit/reveal operations to n per window.
func WithRateLimit(n int, window time.Duration) Option {
	return func(c *Coordinator) {
		c.rateOps = n
		c.rateWindow = window
	}
}

// WithReputation enables trust decay: each protocol violation (bad
// signature, commitment mismatch, duplicate op) subtracts penalty from the
// agent's score and scales its effective rate limit; below min the agent is
// rejected outright.
func WithReputation(min, penalty float64) Option {
	return func(c *Coordinator) {
		c.repMin = min
		c.repPenalty = penalty
	}
}

// WithReputationRecovery restores rate points of trust per admitted clean
// op, capped at 1 — decayed agents can earn their limit back.
func WithReputationRecovery(rate float64) Option {
	return func(c *Coordinator) { c.repRecover = rate }
}

// WithTrustDomain restricts registration and participation to a single
// SPIFFE trust domain — the tenant-isolation boundary in federation.
func WithTrustDomain(domain string) Option {
	return func(c *Coordinator) { c.trustDomain = domain }
}

// WithAdmins authorizes SPIFFE IDs to open and close any auction regardless
// of who opened it (ops tooling, test harnesses).
func WithAdmins(spiffeIDs ...string) Option {
	return func(c *Coordinator) {
		for _, id := range spiffeIDs {
			c.admins[id] = true
		}
	}
}

func NewCoordinator(l *audit.Log, opts ...Option) *Coordinator {
	c := &Coordinator{
		Log:        l,
		cards:      map[string]a2a.CapabilityCard{},
		spiffes:    map[string]string{},
		open:       map[string]string{},
		closed:     map[string]bool{},
		expired:    map[string]bool{},
		deadlines:  map[string]int64{},
		commits:    map[string]map[string][32]byte{},
		reveals:    map[string]map[string]*a2a.TaskBid{},
		results:    map[string]*a2a.ConsensusResult{},
		opLog:      map[string][]time.Time{},
		now:        time.Now,
		rep:        map[string]float64{},
		relayPeers: map[string]bool{},
		relayCount: map[string]int{},

		negotiations:  map[string]*negotiation{},
		maxNegRounds:  32,
		maxNegParties: 8,
		openers:       map[string]string{},
		admins:        map[string]bool{},
		reserves:      map[string]float64{},
		chainedFrom:   map[string]string{},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

func (c *Coordinator) Register(card a2a.CapabilityCard) error {
	if !card.Verify() {
		return ErrBadCard
	}
	if !a2a.ValidSPIFFE(card.SPIFFEID) || !inTrustDomain(card.SPIFFEID, c.trustDomain) {
		return ErrBadSPIFFE
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if owner, dup := c.spiffes[card.SPIFFEID]; dup && owner != card.AgentID {
		return ErrBadSPIFFE
	}
	if c.maxAgents > 0 {
		if _, known := c.cards[card.AgentID]; !known && len(c.cards) >= c.maxAgents {
			return ErrThrottle
		}
	}
	c.cards[card.AgentID] = card
	c.spiffes[card.SPIFFEID] = card.AgentID
	payload, _ := json.Marshal(card)
	c.Log.Append("register", payload)
	return nil
}

// WithAuctionTTL sets a wall-clock time-to-live for open auctions: an
// auction that stays open past its deadline expires — commits and
// reveals are dropped and the open-auction slot is freed (ADR 0011). A
// settled auction is terminal and never expires. 0 disables expiry.
func WithAuctionTTL(d time.Duration) Option {
	return func(c *Coordinator) { c.auctionTTL = d }
}

// Open declares an auction and the capability bidders must hold. The
// unbound form is for in-process callers; over the wire use
// BoundSession.Open so the opener's identity is recorded.
func (c *Coordinator) Open(auctionID, requiredCapability string) error {
	return c.openAuctionTTL(auctionID, requiredCapability, "", c.auctionTTL)
}

// OpenTTL is Open with a per-auction TTL override (0 = coordinator default).
func (c *Coordinator) OpenTTL(auctionID, requiredCapability string, ttl time.Duration) error {
	return c.openAuctionTTL(auctionID, requiredCapability, "", ttl)
}

func (c *Coordinator) openAuction(auctionID, requiredCapability, opener string) error {
	return c.openAuctionTTL(auctionID, requiredCapability, opener, c.auctionTTL)
}

func (c *Coordinator) openAuctionTTL(auctionID, requiredCapability, opener string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.openAuctionLocked(auctionID, requiredCapability, opener, ttl)
}

// openAuctionLocked is openAuctionTTL with c.mu already held — used by
// neg-chain, which opens the bound execution auction inside its own
// critical section.
func (c *Coordinator) openAuctionLocked(auctionID, requiredCapability, opener string, ttl time.Duration) error {
	if _, dup := c.open[auctionID]; dup && !c.closed[auctionID] {
		return fmt.Errorf("auction: %s already open", auctionID)
	}
	if c.maxOpen > 0 {
		live := 0
		for id := range c.open {
			if !c.closed[id] {
				live++
			}
		}
		if live >= c.maxOpen {
			return ErrThrottle
		}
	}
	// Reopening a settled auction starts a fresh round: stale commits,
	// reveals, and results are dropped so old bids can't carry into the
	// new price discovery. (No-ops for a brand-new auction ID.)
	delete(c.commits, auctionID)
	delete(c.reveals, auctionID)
	delete(c.results, auctionID)
	delete(c.reserves, auctionID)
	if src, ok := c.chainedFrom[auctionID]; ok {
		// Reopening a chained auction severs the link back: drop the
		// stale reference from the source negotiation's chain list.
		if n := c.negotiations[src]; n != nil {
			kept := n.chained[:0]
			for _, a := range n.chained {
				if a != auctionID {
					kept = append(kept, a)
				}
			}
			n.chained = kept
		}
	}
	delete(c.chainedFrom, auctionID)
	c.open[auctionID] = requiredCapability
	c.openers[auctionID] = opener
	delete(c.closed, auctionID)
	delete(c.expired, auctionID)
	var deadline int64
	if ttl > 0 {
		deadline = time.Now().Add(ttl).UnixNano()
		c.deadlines[auctionID] = deadline
	} else {
		delete(c.deadlines, auctionID)
	}
	c.Log.Append("open", []byte(fmt.Sprintf("%s|%s|%s|%d", auctionID, requiredCapability, opener, deadline)))
	return nil
}

// touchExpireAuction retires an open auction whose deadline has passed —
// commits, reveals, and the opener record are dropped, the open-cap slot
// is freed, and the transition is audit-logged for replay. Callers must
// hold c.mu.
func (c *Coordinator) touchExpireAuction(auctionID string) {
	if c.closed[auctionID] {
		return // settled auctions are terminal — deadlines do not apply
	}
	dl, ok := c.deadlines[auctionID]
	if !ok || dl == 0 || time.Now().UnixNano() <= dl {
		return
	}
	c.expireAuction(auctionID)
}

func (c *Coordinator) expireAuction(auctionID string) {
	delete(c.open, auctionID)
	delete(c.openers, auctionID)
	delete(c.commits, auctionID)
	delete(c.reveals, auctionID)
	delete(c.deadlines, auctionID)
	delete(c.reserves, auctionID)
	delete(c.chainedFrom, auctionID)
	c.expired[auctionID] = true
	c.Log.Append("expire", []byte(auctionID))
}

// SweepAuctions expires every open auction past its deadline — the
// proactive complement to touch-expire, so un-bid auctions do not wait
// for an op to retire them. Returns the number expired.
func (c *Coordinator) SweepAuctions() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	expired := 0
	for id := range c.open {
		if c.closed[id] {
			continue
		}
		dl, ok := c.deadlines[id]
		if ok && dl > 0 && time.Now().UnixNano() > dl {
			c.expireAuction(id)
			expired++
		}
	}
	return expired
}

// Cancel retires an open auction without settlement — the escape hatch for
// auctions that attracted no bids (Close requires at least one reveal, so
// without cancel an empty auction could never be retired and would leak
// against the open-auction cap). Commits, reveals, and the opener record
// are dropped; a settled auction cannot be cancelled — results stand.
func (c *Coordinator) Cancel(auctionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touchExpireAuction(auctionID)
	if _, ok := c.open[auctionID]; !ok {
		if c.expired[auctionID] {
			return ErrAuctionExpired
		}
		return ErrAuctionNotOpen
	}
	if c.closed[auctionID] {
		return ErrAuctionClosed
	}
	delete(c.open, auctionID)
	delete(c.openers, auctionID)
	delete(c.commits, auctionID)
	delete(c.reveals, auctionID)
	delete(c.deadlines, auctionID)
	delete(c.reserves, auctionID)
	delete(c.chainedFrom, auctionID)
	c.Log.Append("cancel", []byte(auctionID))
	return nil
}

// closeable reports whether peer may settle auctionID: the recorded opener
// or an admin. Auctions opened unbound (in-process) are closeable by anyone.
func (c *Coordinator) closeable(auctionID, peer string) bool {
	opener, ok := c.openers[auctionID]
	if !ok {
		return false
	}
	return opener == "" || opener == peer || c.admins[peer]
}

func (c *Coordinator) Commit(auctionID, agentID string, commit [32]byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	card, ok := c.cards[agentID]
	if !ok {
		return ErrUnregistered
	}
	c.touchExpireAuction(auctionID)
	req, ok := c.open[auctionID]
	if !ok {
		if c.expired[auctionID] {
			return ErrAuctionExpired
		}
		return ErrAuctionNotOpen
	}
	if c.closed[auctionID] {
		return ErrAuctionClosed
	}
	if req != "" && !hasCapability(card, req) {
		return ErrMissingCapability
	}
	if err := c.gate(agentID); err != nil {
		return err
	}
	m := c.commits[auctionID]
	if m == nil {
		m = map[string][32]byte{}
		c.commits[auctionID] = m
	}
	if _, dup := m[agentID]; dup {
		return ErrDuplicateCommit
	}
	if c.maxBids > 0 && len(m) >= c.maxBids {
		return ErrThrottle
	}
	m[agentID] = commit
	rec := append([]byte(auctionID+"|"+agentID), commit[:]...)
	c.Log.Append("commit", rec)
	return nil
}

func (c *Coordinator) Reveal(bid *a2a.TaskBid) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	card, ok := c.cards[bid.AgentID]
	if !ok {
		return ErrUnregistered
	}
	c.touchExpireAuction(bid.AuctionID)
	req, ok := c.open[bid.AuctionID]
	if !ok {
		if c.expired[bid.AuctionID] {
			return ErrAuctionExpired
		}
		return ErrAuctionNotOpen
	}
	if c.closed[bid.AuctionID] {
		return ErrAuctionClosed
	}
	if req != "" && !hasCapability(card, req) {
		return ErrMissingCapability
	}
	if !bid.Verify(&card) {
		c.penalize(bid.AgentID)
		return ErrBadBidSig
	}
	if c.commits[bid.AuctionID][bid.AgentID] != bid.Commitment() {
		c.penalize(bid.AgentID)
		return ErrCommitMismatch
	}
	if res, ok := c.reserves[bid.AuctionID]; ok && bid.Price > res {
		return ErrBidOverReserve
	}
	if err := c.gate(bid.AgentID); err != nil {
		return err
	}
	r := c.reveals[bid.AuctionID]
	if r == nil {
		r = map[string]*a2a.TaskBid{}
		c.reveals[bid.AuctionID] = r
	}
	if _, dup := r[bid.AgentID]; dup {
		return ErrDuplicateReveal
	}
	r[bid.AgentID] = bid
	c.Log.Append("reveal", append(bid.Payload(), bid.Signature...))
	return nil
}

// Close settles the auction Vickrey-style: lowest price wins, pays
// second-lowest. Ties break deterministically on AgentID so outcomes are
// fully reproducible from the audit log.
func (c *Coordinator) Close(auctionID string) (*a2a.ConsensusResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touchExpireAuction(auctionID)
	if _, ok := c.open[auctionID]; !ok {
		if c.expired[auctionID] {
			return nil, ErrAuctionExpired
		}
		return nil, ErrAuctionNotOpen
	}
	if c.closed[auctionID] {
		return nil, ErrAuctionClosed
	}
	bids := make([]*a2a.TaskBid, 0, len(c.reveals[auctionID]))
	for _, b := range c.reveals[auctionID] {
		bids = append(bids, b)
	}
	if len(bids) == 0 {
		return nil, ErrNoBids
	}
	sort.Slice(bids, func(i, j int) bool {
		if bids[i].Price == bids[j].Price {
			return bids[i].AgentID < bids[j].AgentID
		}
		return bids[i].Price < bids[j].Price
	})
	clearing := bids[0].Price
	if len(bids) > 1 {
		clearing = bids[1].Price
	}
	res := &a2a.ConsensusResult{
		AuctionID:     auctionID,
		WinnerID:      bids[0].AgentID,
		ClearingPrice: clearing,
		TotalBids:     len(bids),
	}
	c.closed[auctionID] = true
	c.results[auctionID] = res
	c.Log.Append("result", []byte(fmt.Sprintf(
		"%s|%s|%f|%d", res.AuctionID, res.WinnerID, res.ClearingPrice, res.TotalBids)))
	return res, nil
}

// gate enforces the reputation floor and the reputation-scaled rate limit
// for a commit/reveal op. Caller holds c.mu.
func (c *Coordinator) gate(agentID string) error {
	if c.reputation(agentID) < c.repMin {
		return ErrReputation
	}
	if !c.allow(agentID) {
		return ErrRateLimited
	}
	return nil
}

// Reputation returns the agent's trust score in (0,1]; 1 for agents with no
// recorded violations.
func (c *Coordinator) Reputation(agentID string) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reputation(agentID)
}

// Reputations returns a copy of the decayed-score table — agents absent
// from it are at the default 1.
func (c *Coordinator) Reputations() map[string]float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]float64, len(c.rep))
	for a, r := range c.rep {
		out[a] = r
	}
	return out
}

// GrantPeer authorizes spiffeID as a federated peer coordinator (relay,
// reputation push, peer discovery). Idempotent; transitions are
// audit-logged so rotation survives crash recovery.
func (c *Coordinator) GrantPeer(spiffeID string) error {
	if !a2a.ValidSPIFFE(spiffeID) {
		return ErrBadSPIFFE
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.relayPeers[spiffeID] {
		return nil
	}
	c.relayPeers[spiffeID] = true
	c.Log.Append("peer-grant", []byte(spiffeID))
	return nil
}

// RevokePeer removes spiffeID from the federated-peer allowlist.
// Idempotent; transitions are audit-logged.
func (c *Coordinator) RevokePeer(spiffeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.relayPeers[spiffeID] {
		return
	}
	delete(c.relayPeers, spiffeID)
	c.Log.Append("peer-revoke", []byte(spiffeID))
}

// MergeReputation folds a peer coordinator's scores into the local table
// with min semantics — an agent's trust is the worst any coordinator has
// observed, so reconnecting can never launder a bad record.
func (c *Coordinator) MergeReputation(scores map[string]float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for a, r := range scores {
		if r < c.reputation(a) {
			c.rep[a] = r
		}
	}
	c.repMerges++
	c.Log.Append("rep-merge", []byte(fmt.Sprintf("agents=%d", len(scores))))
}

func (c *Coordinator) reputation(agentID string) float64 {
	if r, ok := c.rep[agentID]; ok {
		return r
	}
	return 1
}

// penalize decays an agent's trust score after a protocol violation and
// records it in the audit log. Caller holds c.mu.
func (c *Coordinator) penalize(agentID string) {
	if c.repPenalty <= 0 {
		return
	}
	r := c.reputation(agentID) - c.repPenalty
	if r < 0 {
		r = 0
	}
	c.rep[agentID] = r
	c.Log.Append("penalty", []byte(fmt.Sprintf("%s|%.2f", agentID, r)))
}

// allow records a commit/reveal op for agentID and reports whether it is
// within the per-identity sliding-window rate limit, scaled down by the
// agent's reputation. Caller holds c.mu.
func (c *Coordinator) allow(agentID string) bool {
	if c.rateOps <= 0 {
		return true
	}
	limit := int(math.Ceil(float64(c.rateOps) * c.reputation(agentID)))
	if limit < 1 {
		return false
	}
	cutoff := c.now().Add(-c.rateWindow)
	ts := c.opLog[agentID]
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		c.opLog[agentID] = kept
		return false
	}
	c.opLog[agentID] = append(kept, c.now())
	if c.repRecover > 0 {
		if r := c.reputation(agentID) + c.repRecover; r < 1 {
			c.rep[agentID] = r
		} else {
			delete(c.rep, agentID)
		}
	}
	return true
}

// inTrustDomain reports whether a spiffe://domain/path ID lives in domain.
// An empty domain means the coordinator accepts all trust domains.
func inTrustDomain(spiffeID, domain string) bool {
	if domain == "" {
		return true
	}
	return trustDomainOf(spiffeID) == domain
}

// trustDomainOf extracts the domain from a spiffe://domain/path ID.
func trustDomainOf(spiffeID string) string {
	rest, ok := strings.CutPrefix(spiffeID, "spiffe://")
	if !ok {
		return ""
	}
	d, _, _ := strings.Cut(rest, "/")
	return d
}

func hasCapability(card a2a.CapabilityCard, want string) bool {
	for _, cap := range card.Capabilities {
		if cap == want {
			return true
		}
	}
	return false
}
