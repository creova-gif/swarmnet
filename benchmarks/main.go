// Command benchmarks runs the seeded auction-vs-static-routing comparison
// required by TASKS.md and docs/evaluation/EVALUATION_METHODOLOGY.md.
// Results are written to benchmarks/results/latest-synthetic.json with the
// environment tier tag "synthetic" — never present them as production proof.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	mrand "math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// Result is one benchmark report. Tier MUST be one of the environment tiers
// defined in docs/evaluation/EVALUATION_METHODOLOGY.md.
type Result struct {
	Tier                  string  `json:"tier"`
	Seed                  int64   `json:"seed"`
	Agents                int     `json:"agents"`
	Tasks                 int     `json:"tasks"`
	AuctionAvgCostPerTask float64 `json:"auction_avg_cost_per_task"`
	StaticAvgCostPerTask  float64 `json:"static_avg_cost_per_task"`
	LLMAvgCostPerTask     float64 `json:"llm_avg_cost_per_task"`
	CostSavingsPct        float64 `json:"cost_savings_pct"`
	CostSavingsVsLLMPct   float64 `json:"cost_savings_vs_llm_pct"`
	DispatchNsPerAuction  float64 `json:"dispatch_ns_per_auction"`
	AwardAccuracy         float64 `json:"award_accuracy"`
	LLMAwardAccuracy      float64 `json:"llm_award_accuracy"`
}

type benchAgent struct {
	priv ed25519.PrivateKey
	card a2a.CapabilityCard
}

func run(seed int64, numAgents, numTasks int) Result {
	rng := mrand.New(mrand.NewSource(seed))
	l := audit.New()
	c := auction.NewCoordinator(l)

	agents := make([]benchAgent, numAgents)
	minAgent, minCost := "", 1e18
	for i := range agents {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			panic(err)
		}
		cost := 5 + 25*rng.Float64() // uniform in [5, 30)
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%02d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/agent-%02d", i),
			Capabilities: []string{"bid"},
			CostPerTask:  cost,
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			panic(err)
		}
		agents[i] = benchAgent{priv: priv, card: card}
		if cost < minCost {
			minCost, minAgent = cost, card.AgentID
		}
	}

	var auctionCost, staticCost, llmCost float64
	var dispatch time.Duration
	correct, llmCorrect := 0, 0
	for task := 0; task < numTasks; task++ {
		auc := fmt.Sprintf("task-%04d", task)

		// Static baseline: round-robin assignment at full list price.
		staticCost += agents[task%numAgents].card.CostPerTask

		// LLM-wrapper baseline: ungrounded cost estimates pick a suboptimal
		// agent, which is then paid its full list price.
		bestEst, llmPick := 1e18, 0
		for i, a := range agents {
			est := a.card.CostPerTask * (1 + rng.NormFloat64()*0.35)
			if est < bestEst {
				bestEst, llmPick = est, i
			}
		}
		llmCost += agents[llmPick].card.CostPerTask
		if agents[llmPick].card.AgentID == minAgent {
			llmCorrect++
		}

		t0 := time.Now()
		if err := c.Open(auc, "bid"); err != nil {
			panic(err)
		}
		for _, a := range agents {
			bid := &a2a.TaskBid{AuctionID: auc, AgentID: a.card.AgentID, Price: a.card.CostPerTask}
			if _, err := rand.Read(bid.Nonce[:]); err != nil {
				panic(err)
			}
			bid.Sign(a.priv)
			if err := c.Commit(auc, bid.AgentID, bid.Commitment()); err != nil {
				panic(err)
			}
			if err := c.Reveal(bid); err != nil {
				panic(err)
			}
		}
		res, err := c.Close(auc)
		if err != nil {
			panic(err)
		}
		dispatch += time.Since(t0)

		auctionCost += res.ClearingPrice
		if res.WinnerID == minAgent {
			correct++
		}
	}

	auctionAvg := auctionCost / float64(numTasks)
	staticAvg := staticCost / float64(numTasks)
	llmAvg := llmCost / float64(numTasks)
	return Result{
		Tier:                  "synthetic",
		Seed:                  seed,
		Agents:                numAgents,
		Tasks:                 numTasks,
		AuctionAvgCostPerTask: auctionAvg,
		StaticAvgCostPerTask:  staticAvg,
		LLMAvgCostPerTask:     llmAvg,
		CostSavingsPct:        100 * (staticAvg - auctionAvg) / staticAvg,
		CostSavingsVsLLMPct:   100 * (llmAvg - auctionAvg) / llmAvg,
		DispatchNsPerAuction:  float64(dispatch.Nanoseconds()) / float64(numTasks),
		AwardAccuracy:         float64(correct) / float64(numTasks),
		LLMAwardAccuracy:      float64(llmCorrect) / float64(numTasks),
	}
}

func main() {
	r := run(42, 20, 100)
	out, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
	dir := filepath.Join("benchmarks", "results")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "latest-synthetic.json"), append(out, '\n'), 0o644); err != nil {
		panic(err)
	}
}
