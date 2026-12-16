package evals

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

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
	Op         string       `json:"op"`
	Agent      int          `json:"agent"`
	Price      float64      `json:"price"`
	Capability string       `json:"capability"`
	Auction    string       `json:"auction"`
	ExpectErr  string       `json:"expect_error"`
	Expect     *expectBlock `json:"expect"`
}

type expectBlock struct {
	Winner        string  `json:"winner"`
	ClearingPrice float64 `json:"clearing_price"`
}

type fixtureV2 struct {
	ID      string      `json:"id"`
	Note    string      `json:"note"`
	Agents  []agentSpec `json:"agents"`
	Options struct {
		TrustDomain string `json:"trust_domain"`
		MaxBids     int    `json:"max_bids"`
		MaxOpen     int    `json:"max_open"`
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
	"ErrDuplicateCommit":   auction.ErrDuplicateCommit,
	"ErrDuplicateReveal":   auction.ErrDuplicateReveal,
	"ErrMissingCapability": auction.ErrMissingCapability,
	"ErrThrottle":          auction.ErrThrottle,
	"ErrRateLimited":       auction.ErrRateLimited,
	"ErrReputation":        auction.ErrReputation,
	"ErrNotPeer":           auction.ErrNotPeer,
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
			c := auction.NewCoordinator(l, opts...)

			privs := make([]ed25519.PrivateKey, len(fx.Agents))
			for i, a := range fx.Agents {
				_, priv, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				privs[i] = priv
				if a.Unregistered {
					continue
				}
				caps := a.Capabilities
				if caps == nil {
					caps = []string{"bid"}
				}
				spiffe := a.SPIFFE
				if spiffe == "" {
					spiffe = fmt.Sprintf("spiffe://swarmnet/agent-%02d", i)
				}
				card := a2a.CapabilityCard{
					AgentID:      fmt.Sprintf("agent-%02d", i),
					SPIFFEID:     spiffe,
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

			for j, o := range fx.Ops {
				switch o.Op {
				case "open":
					checkErr(t, c.Open(auctionOf(o), o.Capability), o.ExpectErr)
				case "commit":
					b := bidFor(o)
					checkErr(t, c.Commit(auctionOf(o), b.AgentID, b.Commitment()), o.ExpectErr)
				case "reveal":
					checkErr(t, c.Reveal(bidFor(o)), o.ExpectErr)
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
