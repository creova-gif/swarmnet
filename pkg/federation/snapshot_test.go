package federation

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func TestReputationSnapshotSharing(t *testing.T) {
	// Coordinator A: agent "a" violates and decays to 0.7.
	l := audit.New()
	ca := auction.NewCoordinator(l, auction.WithReputation(0.5, 0.3))
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{AgentID: "a", SPIFFEID: "spiffe://swarmnet/a", Capabilities: []string{"bid"}}
	card.Sign(priv)
	if err := ca.Register(card); err != nil {
		t.Fatal(err)
	}
	if err := ca.Open("x", "bid"); err != nil {
		t.Fatal(err)
	}
	bid := &a2a.TaskBid{AuctionID: "x", AgentID: "a", Price: 1}
	bid.Sign(priv)
	if err := ca.Commit("x", "a", [32]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := ca.Reveal(bid); err != auction.ErrCommitMismatch {
		t.Fatalf("violation: %v", err)
	}
	scores := ca.Reputations()
	if scores["a"] > 0.71 {
		t.Fatalf("rep = %v, want ~0.7", scores["a"])
	}

	// A signs and exports; B verifies and merges — B now distrusts "a".
	_, coordPriv, _ := ed25519.GenerateKey(rand.Reader)
	snap := &Snapshot{
		CoordinatorID: "spiffe://swarmnet/coordinator-a",
		TrustDomain:   "swarmnet",
		At:            time.Now(),
		Reputation:    scores,
	}
	snap.Sign(coordPriv)
	if !snap.Verify(coordPriv.Public().(ed25519.PublicKey)) {
		t.Fatal("own signature does not verify")
	}

	cb := auction.NewCoordinator(audit.New(), auction.WithReputation(0.5, 0.3))
	cb.MergeReputation(snap.Reputation)
	if r := cb.Reputation("a"); r > 0.71 {
		t.Fatalf("merged rep = %v, want ~0.7", r)
	}
	if r := cb.Reputation("honest"); r != 1 {
		t.Fatalf("unrelated agent rep = %v, want 1", r)
	}

	// Merge is min-only: a later/healthier snapshot cannot launder trust.
	better := map[string]float64{"a": 0.95}
	cb.MergeReputation(better)
	if r := cb.Reputation("a"); r > 0.71 {
		t.Fatalf("rep laundered to %v", r)
	}

	// Forged snapshot fails verification.
	forged := &Snapshot{CoordinatorID: "spiffe://swarmnet/coordinator-a",
		TrustDomain: "swarmnet", At: time.Now(), Reputation: map[string]float64{"a": 0.01}}
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	forged.Sign(otherPriv)
	if forged.Verify(coordPriv.Public().(ed25519.PublicKey)) {
		t.Fatal("forged snapshot verified")
	}
}
