package auction

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

// ErrNotPeer rejects relay attempts from identities not authorized as
// federated peer coordinators.
var ErrNotPeer = errors.New("auction: identity is not an authorized federated peer")

// RelayEntry carries one agent's full bid proof between coordinators:
// the registered card, the sealed commitment, and the revealed bid.
// Everything a relayed entry asserts is independently verifiable — the
// receiving coordinator re-checks the card signature, bid signature, and
// commitment binding, so a peer can censor or delay bids but never forge
// or alter them.
type RelayEntry struct {
	Card   a2a.CapabilityCard
	Commit [32]byte
	Bid    *a2a.TaskBid
}

// WithFederatedPeers authorizes peer coordinator SPIFFE IDs to relay bids
// into local auctions. A peer may only relay cards from its own trust
// domain — it cannot inject agents belonging to other organizations.
func WithFederatedPeers(spiffeIDs ...string) Option {
	return func(c *Coordinator) {
		c.relayPeers = map[string]bool{}
		for _, id := range spiffeIDs {
			c.relayPeers[id] = true
		}
	}
}

// IsPeer reports whether spiffeID is authorized as a federated peer
// coordinator (relay, reputation push, peer discovery).
func (c *Coordinator) IsPeer(spiffeID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.relayPeers[spiffeID]
}

// Relay admits a federated bid through an authorized peer session.
func (s *BoundSession) Relay(e RelayEntry) error {
	if !s.c.relayPeers[s.peer] {
		return ErrNotPeer
	}
	return s.c.relay(s.peer, e)
}

// relay verifies and records a relayed commit+reveal pair. A peer in
// spiffe://D may only relay cards in spiffe://D/*.
func (c *Coordinator) relay(peer string, e RelayEntry) error {
	if !e.Card.Verify() {
		return ErrBadCard
	}
	if !a2a.ValidSPIFFE(e.Card.SPIFFEID) || trustDomainOf(e.Card.SPIFFEID) != trustDomainOf(peer) {
		return ErrBadSPIFFE
	}
	if e.Bid == nil || e.Bid.AgentID != e.Card.AgentID || !e.Bid.Verify(&e.Card) {
		return ErrBadBidSig
	}
	if e.Bid.Commitment() != e.Commit {
		return ErrCommitMismatch
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	capability, ok := c.open[e.Bid.AuctionID]
	if !ok {
		return ErrAuctionNotOpen
	}
	if c.closed[e.Bid.AuctionID] {
		return ErrAuctionClosed
	}
	if !hasCapability(e.Card, capability) {
		return ErrMissingCapability
	}
	if _, seen := c.reveals[e.Bid.AuctionID][e.Bid.AgentID]; seen {
		return nil // dedup: identical relay replay is benign
	}
	if owner, dup := c.spiffes[e.Card.SPIFFEID]; dup && owner != e.Card.AgentID {
		return ErrBadSPIFFE
	}
	if _, known := c.cards[e.Card.AgentID]; !known {
		c.cards[e.Card.AgentID] = e.Card
		c.spiffes[e.Card.SPIFFEID] = e.Card.AgentID
		payload, _ := json.Marshal(e.Card)
		c.Log.Append("register", payload)
	}
	m := c.commits[e.Bid.AuctionID]
	if m == nil {
		m = map[string][32]byte{}
		c.commits[e.Bid.AuctionID] = m
	}
	m[e.Bid.AgentID] = e.Commit
	r := c.reveals[e.Bid.AuctionID]
	if r == nil {
		r = map[string]*a2a.TaskBid{}
		c.reveals[e.Bid.AuctionID] = r
	}
	r[e.Bid.AgentID] = e.Bid
	c.relayCount[peer]++
	c.Log.Append("relay", []byte(fmt.Sprintf("%s|%s|%s|%x", peer, e.Bid.AuctionID, e.Bid.AgentID, e.Commit)))
	c.Log.Append("reveal", append(e.Bid.Payload(), e.Bid.Signature...))
	return nil
}

// Export returns every local commit+reveal pair for an auction so the
// coordinator can relay them to a federated peer.
func (c *Coordinator) Export(auctionID string) []RelayEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []RelayEntry
	for agentID, bid := range c.reveals[auctionID] {
		card, ok := c.cards[agentID]
		if !ok {
			continue
		}
		out = append(out, RelayEntry{
			Card:   card,
			Commit: c.commits[auctionID][agentID],
			Bid:    bid,
		})
	}
	return out
}
