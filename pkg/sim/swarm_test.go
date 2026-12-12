package sim

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/consensus"
)

const n = 20
const faulty = 6 // 30%

type agent struct {
	priv ed25519.PrivateKey
	card a2a.CapabilityCard
}

func TestSwarmAccuracyUnderFaults(t *testing.T) {
	l := audit.New()
	c := auction.NewCoordinator(l)
	agents := make([]agent, n)
	cards := map[string]a2a.CapabilityCard{}
	for i := range agents {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%02d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/agent-%02d", i),
			Capabilities: []string{"bid", "vote"},
			CostPerTask:  10 + float64(i),
			Reliability:  0.95,
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			t.Fatal(err)
		}
		agents[i] = agent{priv: priv, card: card}
		cards[card.AgentID] = card
	}

	const tasks = 10
	correct := 0
	for task := 0; task < tasks; task++ {
		auc := fmt.Sprintf("task-%02d", task)
		if err := c.Open(auc, "bid"); err != nil {
			t.Fatal(err)
		}
		wantWinner := ""
		wantPrice := 1e18
		for i, a := range agents {
			bid := &a2a.TaskBid{
				AuctionID: auc,
				AgentID:   a.card.AgentID,
				Price:     a.card.CostPerTask + float64(task),
			}
			if _, err := rand.Read(bid.Nonce[:]); err != nil {
				t.Fatal(err)
			}
			bid.Sign(a.priv)
			if err := c.Commit(auc, a.card.AgentID, bid.Commitment()); err != nil {
				t.Fatal(err)
			}
			if i < faulty {
				switch i % 3 { // rotate fault behaviors
				case 0: // reveal a different price than committed
					bid.Price += 1000
				case 1: // corrupt the signature
					bid.Signature[0] ^= 0xff
				case 2: // withhold the reveal entirely
					continue
				}
			}
			if err := c.Reveal(bid); err == nil && bid.Price < wantPrice {
				wantPrice, wantWinner = bid.Price, bid.AgentID
			}
		}
		res, err := c.Close(auc)
		if err != nil {
			t.Fatalf("close %s: %v", auc, err)
		}
		if res.WinnerID == wantWinner {
			correct++
		}

		var votes []consensus.Vote
		for i, a := range agents {
			vote := consensus.Vote{AgentID: a.card.AgentID, Result: *res}
			d := consensus.Digest(&vote.Result)
			vote.Signature = ed25519.Sign(a.priv, d[:])
			votes = append(votes, vote)
			if i < faulty { // equivocate: second vote for a forged result
				forged := consensus.Vote{AgentID: a.card.AgentID,
					Result: a2a.ConsensusResult{AuctionID: auc, WinnerID: "mallory"}}
				fd := consensus.Digest(&forged.Result)
				forged.Signature = ed25519.Sign(a.priv, fd[:])
				votes = append(votes, forged)
			}
		}
		out := consensus.Verify(res, votes, cards, n, l)
		if !out.QuorumReached {
			t.Fatalf("task %s: quorum not reached (agree=%d, byz=%d)",
				auc, out.Agreeing, len(out.Byzantine))
		}
	}
	if acc := float64(correct) / tasks; acc < 0.9 {
		t.Fatalf("accuracy %.2f below 0.90 gate", acc)
	}
	if err := l.Verify(); err != nil {
		t.Fatal(err)
	}
}
