package consensus

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func TestQuorumDetectsEquivocation(t *testing.T) {
	const n = 20
	l := audit.New()
	cards := map[string]a2a.CapabilityCard{}
	privs := make([]ed25519.PrivateKey, n)
	for i := range privs {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		id := fmt.Sprintf("agent-%02d", i)
		cards[id] = a2a.CapabilityCard{AgentID: id, PublicKey: priv.Public().(ed25519.PublicKey)}
	}

	res := &a2a.ConsensusResult{AuctionID: "a", WinnerID: "w", ClearingPrice: 10, TotalBids: 3}
	honest := func(i int) Vote {
		v := Vote{AgentID: fmt.Sprintf("agent-%02d", i), Result: *res}
		d := Digest(&v.Result)
		v.Signature = ed25519.Sign(privs[i], d[:])
		return v
	}
	forged := func(i int) Vote {
		v := Vote{AgentID: fmt.Sprintf("agent-%02d", i),
			Result: a2a.ConsensusResult{AuctionID: "a", WinnerID: "mallory"}}
		fd := Digest(&v.Result)
		v.Signature = ed25519.Sign(privs[i], fd[:])
		return v
	}

	// 6 equivocators + 14 honest: equivocators lose ALL votes; the honest
	// 14 must still ratify at exactly the n-f boundary.
	var votes []Vote
	for i := 0; i < n; i++ {
		votes = append(votes, honest(i))
		if i < 6 {
			votes = append(votes, forged(i))
		}
	}
	out := Verify(res, votes, cards, n, l)
	if !out.QuorumReached || out.Agreeing != 14 || len(out.Byzantine) != 6 {
		t.Fatalf("outcome = %+v, want agree=14 byz=6 quorum=true", out)
	}

	// A second vote for the SAME digest is a duplicate, not equivocation:
	// counted once, not flagged.
	votes = nil
	for i := 0; i < n; i++ {
		votes = append(votes, honest(i), honest(i))
	}
	out = Verify(res, votes, cards, n, l)
	if !out.QuorumReached || out.Agreeing != n || len(out.Byzantine) != 0 {
		t.Fatalf("duplicate-vote outcome = %+v, want agree=20 byz=0", out)
	}

	// 13 agreeing votes is below the n-f=14 threshold → quorum fails.
	votes = nil
	for i := 0; i < 13; i++ {
		votes = append(votes, honest(i))
	}
	out = Verify(res, votes, cards, n, l)
	if out.QuorumReached {
		t.Fatalf("quorum reached with %d votes, want failure", out.Agreeing)
	}
}
