package evals

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// v2 fixtures replay operation sequences (open/commit/reveal/close) through
// the real coordinator, so the corpus covers protocol edge cases — lifecycle
// gates, capability checks, commit–reveal binding, throttles, and
// trust-domain registration — not just settlement arithmetic.

type agentSpec struct {
	Cost                float64  `json:"cost"`
	Capabilities        []string `json:"capabilities"`
	SPIFFE              string   `json:"spiffe"`
	Unregistered        bool     `json:"unregistered"`
	ExpectRegisterError string   `json:"expect_register_error"`
}

type opSpec struct {
	Op            string       `json:"op"`
	Agent         int          `json:"agent"`
	Counter       int          `json:"counter"`        // counterparty agent index (neg-open)
	CounterSPIFFE string       `json:"counter_spiffe"` // pending responder SPIFFE (neg-open)
	TTLNanos      int64        `json:"ttl_nanos"`      // per-negotiation TTL override (neg-open)
	Price         float64      `json:"price"`
	Round         int          `json:"round"` // offer round (neg-offer)
	Terms         string       `json:"terms"`
	Capability    string       `json:"capability"`
	Auction       string       `json:"auction"`
	Neg           string       `json:"neg"`           // negotiation ID (neg-* ops)
	Signed        bool         `json:"signed"`        // sign a settle attestation (neg-settle)
	Reason        string       `json:"reason"`        // contestation reason (neg-dispute)
	Parties       []int        `json:"parties"`       // counterparty agent indexes (neg-mopen)
	PartySPIFFEs  []string     `json:"party_spiffes"` // pending counterparty SPIFFEs (neg-mopen)
	Hash          string       `json:"hash"`          // deliverable digest hex (neg-fulfill)
	URI           string       `json:"uri"`           // deliverable locator (neg-fulfill)
	ExpectErr     string       `json:"expect_error"`
	Expect        *expectBlock `json:"expect"`
}

type expectBlock struct {
	Winner         string  `json:"winner"`
	ClearingPrice  float64 `json:"clearing_price"`
	AgreementPrice float64 `json:"agreement_price"`
}

type fixtureV2 struct {
	ID      string      `json:"id"`
	Note    string      `json:"note"`
	Agents  []agentSpec `json:"agents"`
	Options struct {
		TrustDomain   string `json:"trust_domain"`
		MaxBids       int    `json:"max_bids"`
		MaxOpen       int    `json:"max_open"`
		MaxNegRounds  int    `json:"max_neg_rounds"`
		MaxNegParties int    `json:"max_neg_parties"`
	} `json:"options"`
	Ops []opSpec `json:"ops"`
}

var errByName = map[string]error{
	"ErrUnregistered":      auction.ErrUnregistered,
	"ErrBadCard":           auction.ErrBadCard,
	"ErrBadSPIFFE":         auction.ErrBadSPIFFE,
	"ErrBadBidSig":         auction.ErrBadBidSig,
	"ErrCommitMismatch":    auction.ErrCommitMismatch,
	"ErrNoBids":            auction.ErrNoBids,
	"ErrAuctionNotOpen":    auction.ErrAuctionNotOpen,
	"ErrAuctionClosed":     auction.ErrAuctionClosed,
	"ErrAuctionExpired":    auction.ErrAuctionExpired,
	"ErrDuplicateCommit":   auction.ErrDuplicateCommit,
	"ErrDuplicateReveal":   auction.ErrDuplicateReveal,
	"ErrMissingCapability": auction.ErrMissingCapability,
	"ErrThrottle":          auction.ErrThrottle,
	"ErrRateLimited":       auction.ErrRateLimited,
	"ErrReputation":        auction.ErrReputation,
	"ErrNotPeer":           auction.ErrNotPeer,
	"ErrNegNotOpen":        auction.ErrNegNotOpen,
	"ErrNotParty":          auction.ErrNotParty,
	"ErrNotYourTurn":       auction.ErrNotYourTurn,
	"ErrBadOfferSig":       auction.ErrBadOfferSig,
	"ErrNoStandingOffer":   auction.ErrNoStandingOffer,
	"ErrNegExpired":        auction.ErrNegExpired,
	"ErrBadFulfillSig":     auction.ErrBadFulfillSig,
	"ErrTooManyParties":    auction.ErrTooManyParties,
	"ErrBidOverReserve":    auction.ErrBidOverReserve,
}

func loadFixturesV2(t *testing.T) []fixtureV2 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("fixtures", "v2", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	fxs := make([]fixtureV2, 0, len(m.Fixtures))
	for _, name := range m.Fixtures {
		raw, err := os.ReadFile(filepath.Join("fixtures", "v2", name))
		if err != nil {
			t.Fatal(err)
		}
		var fx fixtureV2
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatal(err)
		}
		fxs = append(fxs, fx)
	}
	return fxs
}

func checkErr(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	e, ok := errByName[want]
	if !ok {
		t.Fatalf("unknown expect_error %q", want)
	}
	if !errors.Is(err, e) {
		t.Fatalf("error = %v, want %v", err, e)
	}
}

func TestEdgeCaseFixturesV2(t *testing.T) {
	for _, fx := range loadFixturesV2(t) {
		t.Run(fx.ID, func(t *testing.T) {
			l := audit.New()
			opts := []auction.Option{}
			if fx.Options.TrustDomain != "" {
				opts = append(opts, auction.WithTrustDomain(fx.Options.TrustDomain))
			}
			if fx.Options.MaxBids > 0 {
				opts = append(opts, auction.WithMaxBidsPerAuction(fx.Options.MaxBids))
			}
			if fx.Options.MaxOpen > 0 {
				opts = append(opts, auction.WithMaxOpenAuctions(fx.Options.MaxOpen))
			}
			if fx.Options.MaxNegRounds > 0 {
				opts = append(opts, auction.WithMaxNegRounds(fx.Options.MaxNegRounds))
			}
			if fx.Options.MaxNegParties > 0 {
				opts = append(opts, auction.WithMaxNegParties(fx.Options.MaxNegParties))
			}
			c := auction.NewCoordinator(l, opts...)

			privs := make([]ed25519.PrivateKey, len(fx.Agents))
			spiffes := make([]string, len(fx.Agents))
			for i, a := range fx.Agents {
				_, priv, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				privs[i] = priv
				spiffes[i] = a.SPIFFE
				if spiffes[i] == "" {
					spiffes[i] = fmt.Sprintf("spiffe://swarmnet/agent-%02d", i)
				}
				if a.Unregistered {
					continue
				}
				caps := a.Capabilities
				if caps == nil {
					caps = []string{"bid"}
				}
				card := a2a.CapabilityCard{
					AgentID:      fmt.Sprintf("agent-%02d", i),
					SPIFFEID:     spiffes[i],
					Capabilities: caps,
					CostPerTask:  a.Cost,
				}
				card.Sign(priv)
				checkErr(t, c.Register(card), a.ExpectRegisterError)
			}

			auctionOf := func(o opSpec) string {
				if o.Auction != "" {
					return o.Auction
				}
				return fx.ID
			}
			bidFor := func(o opSpec) *a2a.TaskBid {
				b := &a2a.TaskBid{
					AuctionID: auctionOf(o),
					AgentID:   fmt.Sprintf("agent-%02d", o.Agent),
					Price:     o.Price,
				}
				b.Sign(privs[o.Agent])
				return b
			}

			agentID := func(i int) string { return fmt.Sprintf("agent-%02d", i) }
			negID := func(o opSpec) string {
				if o.Neg != "" {
					return o.Neg
				}
				return fx.ID
			}
			offerFor := func(o opSpec) *a2a.Offer {
				of := &a2a.Offer{
					NegotiationID: negID(o),
					Round:         o.Round,
					AgentID:       agentID(o.Agent),
					Price:         o.Price,
					Terms:         o.Terms,
				}
				of.Sign(privs[o.Agent])
				return of
			}

			for j, o := range fx.Ops {
				switch o.Op {
				case "neg-open":
					sess := c.Session(spiffes[o.Agent])
					counter := o.CounterSPIFFE
					if counter == "" {
						counter = agentID(o.Counter)
					}
					checkErr(t, sess.OpenNegotiationTTL(negID(o), counter, o.Capability, time.Duration(o.TTLNanos)), o.ExpectErr)
				case "neg-mopen":
					sess := c.Session(spiffes[o.Agent])
					rs := append([]string{}, o.PartySPIFFEs...)
					for _, i := range o.Parties {
						rs = append(rs, agentID(i))
					}
					checkErr(t, sess.OpenNegotiationMulti(negID(o), rs, o.Capability, time.Duration(o.TTLNanos)), o.ExpectErr)
				case "neg-offer":
					sess := c.Session(spiffes[o.Agent])
					checkErr(t, sess.Offer(offerFor(o)), o.ExpectErr)
				case "neg-accept":
					sess := c.Session(spiffes[o.Agent])
					ag, err := sess.Accept(negID(o))
					checkErr(t, err, o.ExpectErr)
					if err != nil {
						continue
					}
					if o.Expect != nil && o.Expect.AgreementPrice != 0 {
						if ag == nil || ag.Price != o.Expect.AgreementPrice {
							t.Fatalf("op %d: agreement price = %v, want %v", j, ag, o.Expect.AgreementPrice)
						}
					}
				case "neg-decline":
					sess := c.Session(spiffes[o.Agent])
					checkErr(t, sess.Decline(negID(o)), o.ExpectErr)
				case "neg-settle":
					sess := c.Session(spiffes[o.Agent])
					var att *a2a.Attestation
					if o.Signed {
						att = &a2a.Attestation{NegotiationID: negID(o), Peer: spiffes[o.Agent]}
						att.Sign(privs[o.Agent])
					}
					checkErr(t, sess.Settle(negID(o), att), o.ExpectErr)
				case "neg-dispute":
					sess := c.Session(spiffes[o.Agent])
					checkErr(t, sess.Dispute(negID(o), o.Reason), o.ExpectErr)
				case "neg-fulfill":
					sess := c.Session(spiffes[o.Agent])
					var h [32]byte
					if o.Hash != "" {
						hb, err := hex.DecodeString(o.Hash)
						if err != nil || len(hb) != 32 {
							t.Fatalf("op %d: bad fulfillment hash", j)
						}
						copy(h[:], hb)
					}
					f := &a2a.Fulfillment{NegotiationID: negID(o), Peer: spiffes[o.Agent], Hash: h, URI: o.URI}
					f.Sign(privs[o.Agent])
					checkErr(t, sess.Fulfill(negID(o), f), o.ExpectErr)
				case "neg-chain":
					sess := c.Session(spiffes[o.Agent])
					checkErr(t, sess.Chain(negID(o), auctionOf(o)), o.ExpectErr)
				case "open":
					checkErr(t, c.OpenTTL(auctionOf(o), o.Capability, time.Duration(o.TTLNanos)), o.ExpectErr)
				case "commit":
					b := bidFor(o)
					checkErr(t, c.Commit(auctionOf(o), b.AgentID, b.Commitment()), o.ExpectErr)
				case "reveal":
					checkErr(t, c.Reveal(bidFor(o)), o.ExpectErr)
				case "cancel":
					checkErr(t, c.Cancel(auctionOf(o)), o.ExpectErr)
				case "close":
					res, err := c.Close(auctionOf(o))
					checkErr(t, err, o.ExpectErr)
					if err != nil {
						continue
					}
					if o.Expect != nil {
						if res.WinnerID != o.Expect.Winner {
							t.Fatalf("op %d: winner = %s, want %s", j, res.WinnerID, o.Expect.Winner)
						}
						if res.ClearingPrice != o.Expect.ClearingPrice {
							t.Fatalf("op %d: clearing = %v, want %v", j, res.ClearingPrice, o.Expect.ClearingPrice)
						}
					}
				default:
					t.Fatalf("op %d: unknown op %q", j, o.Op)
				}
			}
			if err := l.Verify(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
