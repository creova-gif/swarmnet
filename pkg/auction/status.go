package auction

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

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
	Deadline   *time.Time           `json:"deadline,omitempty"`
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

// NegotiationInfo is one bilateral negotiation as seen by the
// coordinator: parties, lifecycle state, rounds, the standing offer's
// price (if any), and the agreement once reached.
type NegotiationInfo struct {
	ID         string         `json:"id"`
	Initiator  string         `json:"initiator"`
	Responder  string         `json:"responder"`
	Peers      [2]string      `json:"peers"` // party SPIFFE IDs [initiator, responder]
	Capability string         `json:"capability,omitempty"`
	State      string         `json:"state"` // open|agreed|declined|expired
	Rounds     int            `json:"rounds"`
	Standing   *float64       `json:"standing_price,omitempty"`
	Deadline   *time.Time     `json:"deadline,omitempty"`
	Agreement  *a2a.Agreement `json:"agreement,omitempty"`
	// SettledBy lists the party SPIFFE IDs that have attested execution;
	// state flips to "settled" once both parties attest.
	SettledBy []string `json:"settled_by,omitempty"`
	// Attestations are the signed execution claims — portable proofs a
	// third party can verify offline against the parties' cards.
	Attestations []a2a.Attestation `json:"attestations,omitempty"`
	// DisputedBy/DisputeReason record a formal contestation (state
	// "disputed"): which party raised it and why.
	DisputedBy    string `json:"disputed_by,omitempty"`
	DisputeReason string `json:"dispute_reason,omitempty"`
}

// Status is a point-in-time snapshot of coordinator state.
type Status struct {
	Agents       []AgentInfo       `json:"agents"`
	Auctions     []AuctionInfo     `json:"auctions"`
	Negotiations []NegotiationInfo `json:"negotiations"`
	Federation   FederationInfo    `json:"federation"`
	Events       int               `json:"events"`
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
		var deadline *time.Time
		if dl := c.deadlines[id]; dl > 0 {
			t := time.Unix(0, dl)
			deadline = &t
		}
		st.Auctions = append(st.Auctions, AuctionInfo{
			ID:         id,
			Capability: req,
			Opener:     c.openers[id],
			Deadline:   deadline,
			Commits:    len(c.commits[id]),
			Reveals:    len(c.reveals[id]),
			Closed:     c.closed[id],
			Result:     c.results[id],
		})
	}
	for id, n := range c.negotiations {
		var deadline *time.Time
		if n.deadline > 0 {
			t := time.Unix(0, n.deadline)
			deadline = &t
		}
		info := NegotiationInfo{
			ID:         id,
			Initiator:  n.initiator,
			Responder:  n.responder,
			Peers:      n.peers,
			Capability: n.capability,
			State:      n.state.String(),
			Rounds:     n.offers,
			Deadline:   deadline,
			Agreement:  n.agreement,
		}
		for _, peer := range n.peers {
			if n.attested[peer] {
				info.SettledBy = append(info.SettledBy, peer)
			}
			if att := n.attestSigs[peer]; att != nil {
				info.Attestations = append(info.Attestations, *att)
			}
		}
		info.DisputedBy = n.disputedBy
		info.DisputeReason = n.disputeWhy
		if n.standing != nil {
			p := n.standing.Price
			info.Standing = &p
		}
		st.Negotiations = append(st.Negotiations, info)
	}
	sort.Slice(st.Negotiations, func(i, j int) bool {
		return st.Negotiations[i].ID < st.Negotiations[j].ID
	})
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
			// Payload: id|capability|opener[|deadline] — the optional
			// deadline field predates auction TTL (3-part payloads
			// decode with deadline 0).
			parts := strings.SplitN(string(ev.Payload), "|", 4)
			if len(parts) < 3 {
				continue
			}
			c.open[parts[0]] = parts[1]
			c.openers[parts[0]] = parts[2]
			// Mirror openAuction's reopen semantics: a re-opened auction
			// starts fresh, so earlier rounds' state is dropped.
			delete(c.closed, parts[0])
			delete(c.expired, parts[0])
			delete(c.commits, parts[0])
			delete(c.reveals, parts[0])
			delete(c.results, parts[0])
			delete(c.deadlines, parts[0])
			if len(parts) == 4 {
				if dl, err := strconv.ParseInt(parts[3], 10, 64); err == nil && dl > 0 {
					c.deadlines[parts[0]] = dl
				}
			}
		case "expire":
			id := string(ev.Payload)
			delete(c.open, id)
			delete(c.openers, id)
			delete(c.commits, id)
			delete(c.reveals, id)
			delete(c.deadlines, id)
			c.expired[id] = true
		case "cancel":
			id := string(ev.Payload)
			delete(c.open, id)
			delete(c.openers, id)
			delete(c.commits, id)
			delete(c.reveals, id)
			delete(c.deadlines, id)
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
		case "neg-open":
			// Payload: neg|initiator|responder|capability[|deadline] —
			// responder is a registered agent ID or a bare SPIFFE ID
			// (pending responder); the optional deadline field predates
			// TTL (4-part payloads decode with deadline 0).
			parts := strings.SplitN(string(ev.Payload), "|", 5)
			if len(parts) < 4 {
				continue
			}
			ic, ok1 := c.cards[parts[1]]
			if !ok1 {
				continue
			}
			n := &negotiation{
				id: parts[0], initiator: parts[1],
				peers: [2]string{ic.SPIFFEID, ""}, capability: parts[3],
			}
			if len(parts) == 5 {
				if dl, err := strconv.ParseInt(parts[4], 10, 64); err == nil {
					n.deadline = dl
				}
			}
			if rc, ok2 := c.cards[parts[2]]; ok2 {
				n.responder = parts[2]
				n.peers[1] = rc.SPIFFEID
			} else if a2a.ValidSPIFFE(parts[2]) {
				n.peers[1] = parts[2]
			} else {
				continue
			}
			c.negotiations[parts[0]] = n
		case "neg-offer":
			var o a2a.Offer
			if err := json.Unmarshal(ev.Payload, &o); err != nil {
				continue
			}
			n := c.negotiations[o.NegotiationID]
			if n == nil || n.state != negOpen {
				continue
			}
			if n.turn == 1 && n.responder == "" {
				n.responder = o.AgentID // pending responder binds on first offer
			}
			n.standing = &o
			n.offers++
			n.turn = 1 - n.turn
		case "neg-relay":
			// Payload: peer|neg|agent — relayed offer counter.
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) == 3 {
				c.relayCount[parts[0]]++
			}
		case "neg-accept":
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) != 2 {
				continue
			}
			n := c.negotiations[parts[0]]
			if n == nil || n.standing == nil {
				continue
			}
			n.state = negAgreed
			n.agreement = &a2a.Agreement{
				NegotiationID: n.id, InitiatorID: n.initiator, ResponderID: n.responder,
				Capability: n.capability, Price: n.standing.Price,
				Terms: n.standing.Terms, Rounds: n.offers,
			}
		case "neg-decline":
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) != 2 {
				continue
			}
			if n := c.negotiations[parts[0]]; n != nil {
				n.state = negDeclined
			}
		case "neg-settle":
			parts := strings.Split(string(ev.Payload), "|")
			if len(parts) < 2 {
				continue
			}
			if n := c.negotiations[parts[0]]; n != nil {
				sp := parts[1]
				if n.attested == nil {
					n.attested = map[string]bool{}
				}
				n.attested[sp] = true
				if len(parts) == 3 {
					if sig, err := hex.DecodeString(parts[2]); err == nil {
						if n.attestSigs == nil {
							n.attestSigs = map[string]*a2a.Attestation{}
						}
						n.attestSigs[sp] = &a2a.Attestation{NegotiationID: parts[0], Peer: sp, Signature: sig}
					}
				}
				if n.state == negAgreed && n.attested[n.peers[0]] && n.attested[n.peers[1]] {
					n.state = negSettled
				}
			}
		case "neg-dispute":
			parts := strings.SplitN(string(ev.Payload), "|", 3)
			if len(parts) != 3 {
				continue
			}
			if n := c.negotiations[parts[0]]; n != nil && n.state == negAgreed {
				n.state = negDisputed
				n.disputedBy = parts[1]
				if why, err := hex.DecodeString(parts[2]); err == nil {
					n.disputeWhy = string(why)
				}
			}
		case "neg-expire":
			if n := c.negotiations[string(ev.Payload)]; n != nil {
				n.state = negExpired
				n.standing = nil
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
