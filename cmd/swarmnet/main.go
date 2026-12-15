// Command swarmnet runs a self-contained demo of the A2A auction pipeline:
// agent registration -> sealed-bid Vickrey auction -> Byzantine quorum vote ->
// audit-chain verification. Deterministic given -seed.
//
// Subcommand: swarmnet audit replay <file> — verify a persisted audit log
// and print a human-readable event timeline.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	mrand "math/rand"
	"os"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/consensus"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "audit" {
		auditReplay(os.Args[2:])
		return
	}
	agents := flag.Int("agents", 20, "registered agents")
	faulty := flag.Int("faulty", 6, "faulty agents (commit/reveal mismatches + equivocating votes)")
	seed := flag.Int64("seed", 42, "PRNG seed for agent costs")
	flag.Parse()

	rng := mrand.New(mrand.NewSource(*seed))
	l := audit.New()
	c := auction.NewCoordinator(l)

	type a struct {
		priv ed25519.PrivateKey
		card a2a.CapabilityCard
		sess *auction.BoundSession
	}
	fleet := make([]a, *agents)
	for i := range fleet {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			panic(err)
		}
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%02d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/agent-%02d", i),
			Capabilities: []string{"bid", "vote"},
			CostPerTask:  5 + 25*rng.Float64(),
		}
		card.Sign(priv)
		sess := c.Session(card.SPIFFEID)
		if err := sess.Register(card); err != nil {
			panic(err)
		}
		fleet[i] = a{priv: priv, card: card, sess: sess}
	}

	if err := c.Open("demo-task", "bid"); err != nil {
		panic(err)
	}
	revealed := 0
	for i, ag := range fleet {
		bid := &a2a.TaskBid{AuctionID: "demo-task", AgentID: ag.card.AgentID, Price: ag.card.CostPerTask}
		if _, err := rand.Read(bid.Nonce[:]); err != nil {
			panic(err)
		}
		bid.Sign(ag.priv)
		if err := ag.sess.Commit("demo-task", bid.AgentID, bid.Commitment()); err != nil {
			panic(err)
		}
		if i < *faulty && i%2 == 0 { // half the faulty set forges its reveal
			bid.Price *= 100
		}
		if i < *faulty && i%2 == 1 { // half withholds
			continue
		}
		if err := ag.sess.Reveal(bid); err == nil {
			revealed++
		}
	}

	res, err := c.Close("demo-task")
	if err != nil {
		fmt.Fprintln(os.Stderr, "auction failed:", err)
		os.Exit(1)
	}

	var votes []consensus.Vote
	for i, ag := range fleet {
		v := consensus.Vote{AgentID: ag.card.AgentID, Result: *res}
		d := consensus.Digest(&v.Result)
		v.Signature = ed25519.Sign(ag.priv, d[:])
		votes = append(votes, v)
		if i < *faulty { // equivocate with a forged result
			f := consensus.Vote{AgentID: ag.card.AgentID,
				Result: a2a.ConsensusResult{AuctionID: "demo-task", WinnerID: "mallory"}}
			fd := consensus.Digest(&f.Result)
			f.Signature = ed25519.Sign(ag.priv, fd[:])
			votes = append(votes, f)
		}
	}
	cards := map[string]a2a.CapabilityCard{}
	for _, ag := range fleet {
		cards[ag.card.AgentID] = ag.card
	}
	out := consensus.Verify(res, votes, cards, *agents, l)

	report := map[string]any{
		"auction":           res,
		"valid_reveals":     revealed,
		"quorum_reached":    out.QuorumReached,
		"agreeing_votes":    out.Agreeing,
		"byzantine_flagged": out.Byzantine,
		"audit_events":      l.Len(),
		"audit_chain_ok":    l.Verify() == nil,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		panic(err)
	}
	if !out.QuorumReached {
		os.Exit(1)
	}
}

// auditReplay implements `swarmnet audit replay <file>`: loads a persisted
// JSONL audit log, verifies the hash chain, and prints the event timeline.
func auditReplay(args []string) {
	fs := flag.NewFlagSet("audit replay", flag.ExitOnError)
	quiet := fs.Bool("q", false, "only print the chain verification result")
	if len(args) > 0 && args[0] == "replay" {
		args = args[1:]
	}
	fs.Parse(args)
	if fs.NArg() != 1 || fs.Arg(0) == "" {
		fmt.Fprintln(os.Stderr, "usage: swarmnet audit replay [-q] <audit.jsonl>")
		os.Exit(2)
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer f.Close()
	l, err := audit.Load(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "audit chain INVALID:", err)
		os.Exit(1)
	}
	if !*quiet {
		for _, ev := range l.Events() {
			var pretty json.RawMessage = ev.Payload
			fmt.Printf("#%-4d %-16s %s\n", ev.Seq, ev.Type, pretty)
		}
	}
	head := "genesis"
	if l.Len() > 0 {
		head = fmt.Sprintf("%x", l.Events()[l.Len()-1].Hash[:8])
	}
	fmt.Printf("chain verified: %d events, head %s\n", l.Len(), head)
}
