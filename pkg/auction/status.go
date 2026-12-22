package auction

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// AgentInfo is one registered agent as seen by the coordinator.
type AgentInfo struct {
	AgentID      string   `json:"agent_id"`
	SPIFFEID     string   `json:"spiffe_id"`
	Capabilities []string `json:"capabilities"`
	Reputation   float64  `json:"reputation"`
}

// AuctionInfo is one auction's live or settled state.
type AuctionInfo struct {
	ID         string               `json:"id"`
	Capability string               `json:"capability"`
	Opener     string               `json:"opener"`
	Commits    int                  `json:"commits"`
	Reveals    int                  `json:"reveals"`
	Closed     bool                 `json:"closed"`
	Result     *a2a.ConsensusResult `json:"result,omitempty"`
}

// PeerInfo is one authorized federated peer coordinator and how many of
// its relayed entries have been admitted locally.
type PeerInfo struct {
	SPIFFEID string `json:"spiffe_id"`
	Relays   int    `json:"relays"`
}

// FederationInfo summarizes cross-coordinator state: the authorized peer
// allowlist, per-peer admitted relay counts, and reputation merges
// ingested — the observability surface for federated clearing.
type FederationInfo struct {
	Peers     []PeerInfo `json:"peers"`
	RepMerges int        `json:"rep_merges"`
}

// Status is a point-in-time snapshot of coordinator state.
type Status struct {
	Agents     []AgentInfo    `json:"agents"`
	Auctions   []AuctionInfo  `json:"auctions"`
	Federation FederationInfo `json:"federation"`
	Events     int            `json:"events"`
}

// Status returns a consistent snapshot for ops surfaces (wire `status` op,
// /status HTTP endpoint, console).
func (c *Coordinator) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{Events: c.Log.Len()}
	for id, card := range c.cards {
		st.Agents = append(st.Agents, AgentInfo{
			AgentID:      id,
			SPIFFEID:     card.SPIFFEID,
			Capabilities: card.Capabilities,
			Reputation:   c.reputation(id),
		})
	}
	for id, req := range c.open {
		st.Auctions = append(st.Auctions, AuctionInfo{
			ID:         id,
			Capability: req,
			Opener:     c.openers[id],
			Commits:    len(c.commits[id]),
			Reveals:    len(c.reveals[id]),
			Closed:     c.closed[id],
			Result:     c.results[id],
		})
	}
	st.Federation.RepMerges = c.repMerges
	for id := range c.relayPeers {
		st.Federation.Peers = append(st.Federation.Peers, PeerInfo{
			SPIFFEID: id,
			Relays:   c.relayCount[id],
		})
	}
	sort.Slice(st.Federation.Peers, func(i, j int) bool {
		return st.Federation.Peers[i].SPIFFEID < st.Federation.Peers[j].SPIFFEID
	})
	return st
}

// Restore rebuilds coordinator state from a loaded audit log — the crash
// recovery path for `swarmnetd -audit`. Cards, open auctions, commitments,
// reveals, settled results, peer allowlist transitions, and relay/rep-merge
// counters are all reconstructed. Events from the legacy (pre-persistence)
// payload format that can't be parsed are skipped. The log is the
// state-of-record: a replayed peer-revoke overrides WithFederatedPeers
// flags applied at construction (ADR 0006).
func (c *Coordinator) Restore(l *audit.Log) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ev := range l.Events() {
		switch ev.Type {
		case "register":
			var card a2a.CapabilityCard
			if err := json.Unmarshal(ev.Payload, &card); err != nil {
				continue // legacy canonical payload — card unrecoverable
			}
			c.cards[card.AgentID] = card
			c.spiffes[card.SPIFFEID] = card.AgentID
		case "open":
			parts := strings.SplitN(string(ev.Payload), "|", 3)
			if len(parts) != 3 {
				continue
			}
			c.open[parts[0]] = parts[1]
			c.openers[parts[0]] = parts[2]
			// Mirror openAuction's reopen semantics: a re-opened auction
			// starts fresh, so earlier rounds' state is dropped.
			delete(c.closed, parts[0])
			delete(c.commits, parts[0])
			delete(c.reveals, parts[0])
			delete(c.results, parts[0])
		case "commit":
			id, agent, commit, ok := parseCommit(ev.Payload)
			if !ok {
				continue
			}
			m := c.commits[id]
			if m == nil {
				m = map[string][32]byte{}
				c.commits[id] = m
			}
			m[agent] = commit
		case "reveal":
			bid, ok := parseReveal(ev.Payload)
			if !ok {
				continue
			}
			r := c.reveals[bid.AuctionID]
			if r == nil {
				r = map[string]*a2a.TaskBid{}
				c.reveals[bid.AuctionID] = r
			}
			r[bid.AgentID] = bid
		case "result":
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) != 4 {
				continue
			}
			clearing, err1 := strconv.ParseFloat(parts[2], 64)
			total, err2 := strconv.Atoi(parts[3])
			if err1 != nil || err2 != nil {
				continue
			}
			c.closed[parts[0]] = true
			c.results[parts[0]] = &a2a.ConsensusResult{
				AuctionID: parts[0], WinnerID: parts[1],
				ClearingPrice: clearing, TotalBids: total,
			}
		case "peer-grant":
			c.relayPeers[string(ev.Payload)] = true
		case "peer-revoke":
			delete(c.relayPeers, string(ev.Payload))
		case "relay":
			// Payload: peer|auction|agent|commit-hex
			if i := strings.IndexByte(string(ev.Payload), '|'); i > 0 {
				c.relayCount[string(ev.Payload[:i])]++
			}
		case "rep-merge":
			c.repMerges++
		case "penalty":
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) != 2 {
				continue
			}
			if r, err := strconv.ParseFloat(parts[1], 64); err == nil {
				c.rep[parts[0]] = r
			}
		}
	}
	return nil
}

// parseCommit decodes a commit record: "auction|agent" + 32-byte commitment.
func parseCommit(b []byte) (auctionID, agent string, commit [32]byte, ok bool) {
	i := strings.IndexByte(string(b), '|')
	if i < 0 || len(b) < i+1+32 {
		return "", "", commit, false
	}
	rest := b[i+1:]
	if len(rest) < 32 {
		return "", "", commit, false
	}
	copy(commit[:], rest[len(rest)-32:])
	return string(b[:i]), string(rest[:len(rest)-32]), commit, true
}

// parseReveal decodes a reveal record: bid.Payload() + 64-byte signature.
// Payload layout: auction|agent + 16 bytes (price, eta LE) + 16-byte nonce.
func parseReveal(b []byte) (*a2a.TaskBid, bool) {
	if len(b) < 64+16+16+1 {
		return nil, false
	}
	i := strings.IndexByte(string(b), '|')
	if i < 0 {
		return nil, false
	}
	rest := b[i+1:]
	if len(rest) < 96 {
		return nil, false
	}
	bid := &a2a.TaskBid{AuctionID: string(b[:i])}
	bid.AgentID = string(rest[:len(rest)-96])
	fixed := rest[len(rest)-96:]
	bid.Price = math.Float64frombits(binary.LittleEndian.Uint64(fixed[0:8]))
	bid.ETAMs = math.Float64frombits(binary.LittleEndian.Uint64(fixed[8:16]))
	copy(bid.Nonce[:], fixed[16:32])
	bid.Signature = append([]byte{}, fixed[32:]...)
	return bid, true
}
