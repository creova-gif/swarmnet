// Package evals replays versioned edge-case fixtures from fixtures/v1 through
// the real auction coordinator. Fixture provenance lives in manifest.json.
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
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

type fixture struct {
	ID     string `json:"id"`
	Agents []struct {
		Cost float64 `json:"cost"`
	} `json:"agents"`
	Expect struct {
		Winner        string  `json:"winner"`
		ClearingPrice float64 `json:"clearing_price"`
		Error         string  `json:"error"`
	} `json:"expect"`
}

type manifest struct {
	Version  string   `json:"version"`
	Fixtures []string `json:"fixtures"`
}

func loadFixtures(t *testing.T) []fixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("fixtures", "v1", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	fxs := make([]fixture, 0, len(m.Fixtures))
	for _, name := range m.Fixtures {
		raw, err := os.ReadFile(filepath.Join("fixtures", "v1", name))
		if err != nil {
			t.Fatal(err)
		}
		var fx fixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatal(err)
		}
		fxs = append(fxs, fx)
	}
	return fxs
}

func TestEdgeCaseFixtures(t *testing.T) {
	for _, fx := range loadFixtures(t) {
		t.Run(fx.ID, func(t *testing.T) {
			l := audit.New()
			c := auction.NewCoordinator(l)
			privs := make([]ed25519.PrivateKey, len(fx.Agents))
			for i, a := range fx.Agents {
				_, priv, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				privs[i] = priv
				card := a2a.CapabilityCard{
					AgentID:      fmt.Sprintf("agent-%02d", i),
					SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/agent-%02d", i),
					Capabilities: []string{"bid"},
					CostPerTask:  a.Cost,
				}
				card.Sign(priv)
				if err := c.Register(card); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Open(fx.ID, "bid"); err != nil {
				t.Fatal(err)
			}
			for i, a := range fx.Agents {
				bid := &a2a.TaskBid{
					AuctionID: fx.ID,
					AgentID:   fmt.Sprintf("agent-%02d", i),
					Price:     a.Cost,
				}
				bid.Sign(privs[i])
				if err := c.Commit(fx.ID, bid.AgentID, bid.Commitment()); err != nil {
					t.Fatal(err)
				}
				if err := c.Reveal(bid); err != nil {
					t.Fatal(err)
				}
			}
			res, err := c.Close(fx.ID)
			if fx.Expect.Error != "" {
				want := map[string]error{"ErrNoBids": auction.ErrNoBids}[fx.Expect.Error]
				if !errors.Is(err, want) {
					t.Fatalf("close err = %v, want %v", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.WinnerID != fx.Expect.Winner {
				t.Fatalf("winner = %s, want %s", res.WinnerID, fx.Expect.Winner)
			}
			if res.ClearingPrice != fx.Expect.ClearingPrice {
				t.Fatalf("clearing = %v, want %v", res.ClearingPrice, fx.Expect.ClearingPrice)
			}
			if err := l.Verify(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
