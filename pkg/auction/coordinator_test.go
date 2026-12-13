package auction

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func setup(t *testing.T, n int) (*Coordinator, []ed25519.PrivateKey) {
	t.Helper()
	c := NewCoordinator(audit.New())
	privs := make([]ed25519.PrivateKey, n)
	for i := range privs {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("a%d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/a%d", i),
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			t.Fatal(err)
		}
	}
	return c, privs
}

func bidFor(t *testing.T, auc, agent string, price float64, priv ed25519.PrivateKey) *a2a.TaskBid {
	t.Helper()
	b := &a2a.TaskBid{AuctionID: auc, AgentID: agent, Price: price}
	if _, err := rand.Read(b.Nonce[:]); err != nil {
		t.Fatal(err)
	}
	b.Sign(priv)
	return b
}

func TestVickreyClearing(t *testing.T) {
	c, privs := setup(t, 3)
	if err := c.Open("x", "bid"); err != nil {
		t.Fatal(err)
	}
	prices := []float64{5, 3, 7}
	for i, priv := range privs {
		bid := bidFor(t, "x", fmt.Sprintf("a%d", i), prices[i], priv)
		if err := c.Commit("x", bid.AgentID, bid.Commitment()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.Close("x")
	if err != nil {
		t.Fatal(err)
	}
	if res.WinnerID != "a1" {
		t.Fatalf("winner = %s, want a1", res.WinnerID)
	}
	if res.ClearingPrice != 5 {
		t.Fatalf("clearing = %v, want 5 (second-lowest)", res.ClearingPrice)
	}
}

func TestDeterministicTieBreak(t *testing.T) {
	c, privs := setup(t, 3)
	if err := c.Open("t", "bid"); err != nil {
		t.Fatal(err)
	}
	for i, priv := range privs {
		bid := bidFor(t, "t", fmt.Sprintf("a%d", i), 10, priv)
		if err := c.Commit("t", bid.AgentID, bid.Commitment()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.Close("t")
	if err != nil {
		t.Fatal(err)
	}
	if res.WinnerID != "a0" {
		t.Fatalf("tie winner = %s, want a0 (lexicographic)", res.WinnerID)
	}
}

func TestRegisterRejectsBadCardAndSPIFFE(t *testing.T) {
	c := NewCoordinator(audit.New())
	card := a2a.CapabilityCard{AgentID: "x", SPIFFEID: "spiffe://swarmnet/x"}
	if err := c.Register(card); err != ErrBadCard {
		t.Fatalf("unsigned card: %v, want ErrBadCard", err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	card.SPIFFEID = "not-a-spiffe-id"
	card.Sign(priv)
	if err := c.Register(card); err != ErrBadSPIFFE {
		t.Fatalf("bad spiffe: %v, want ErrBadSPIFFE", err)
	}
}

func TestLifecycleGates(t *testing.T) {
	c, privs := setup(t, 2)
	bid := bidFor(t, "ghost", "a0", 1, privs[0])
	if err := c.Commit("ghost", "a0", bid.Commitment()); err != ErrAuctionNotOpen {
		t.Fatalf("commit on unopened auction: %v, want ErrAuctionNotOpen", err)
	}
	if err := c.Open("y", "bid"); err != nil {
		t.Fatal(err)
	}
	bid = bidFor(t, "y", "a0", 1, privs[0])
	if err := c.Commit("y", bid.AgentID, bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(bid); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(bid); err != ErrDuplicateReveal {
		t.Fatalf("second reveal: %v, want ErrDuplicateReveal", err)
	}
	if _, err := c.Close("y"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Close("y"); err != ErrAuctionClosed {
		t.Fatalf("re-close: %v, want ErrAuctionClosed", err)
	}
	bid = bidFor(t, "y", "a1", 2, privs[1])
	if err := c.Reveal(bid); err != ErrAuctionClosed {
		t.Fatalf("reveal on closed: %v, want ErrAuctionClosed", err)
	}
}

func TestCapabilityGate(t *testing.T) {
	c, privs := setup(t, 2)
	if err := c.Open("z", "execute"); err != nil {
		t.Fatal(err)
	}
	bid := bidFor(t, "z", "a0", 1, privs[0])
	if err := c.Commit("z", bid.AgentID, bid.Commitment()); err != ErrMissingCapability {
		t.Fatalf("commit without capability: %v, want ErrMissingCapability", err)
	}
}

func TestThrottleLimits(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithMaxBidsPerAuction(2), WithMaxOpenAuctions(1))
	privs := make([]ed25519.PrivateKey, 3)
	for i := range privs {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("t%d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/t%d", i),
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Open("one", "bid"); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("two", "bid"); err != ErrThrottle {
		t.Fatalf("second open: %v, want ErrThrottle", err)
	}
	for i := range privs {
		bid := bidFor(t, "one", fmt.Sprintf("t%d", i), 1, privs[i])
		err := c.Commit("one", bid.AgentID, bid.Commitment())
		if i < 2 && err != nil {
			t.Fatal(err)
		}
		if i == 2 && err != ErrThrottle {
			t.Fatalf("third commit: %v, want ErrThrottle", err)
		}
	}
}

func TestPerIdentityRateLimit(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithRateLimit(2, time.Minute))
	now := time.Unix(0, 0)
	c.now = func() time.Time { return now }
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{AgentID: "a", SPIFFEID: "spiffe://swarmnet/a", Capabilities: []string{"bid"}}
	card.Sign(priv)
	if err := c.Register(card); err != nil {
		t.Fatal(err)
	}
	for _, auc := range []string{"a1", "a2"} {
		if err := c.Open(auc, "bid"); err != nil {
			t.Fatal(err)
		}
	}
	b1 := bidFor(t, "a1", "a", 1, priv)
	b2 := bidFor(t, "a2", "a", 1, priv)
	if err := c.Commit("a1", "a", b1.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(b1); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit("a2", "a", b2.Commitment()); err != ErrRateLimited {
		t.Fatalf("third op inside window: %v, want ErrRateLimited", err)
	}
	now = now.Add(2 * time.Minute)
	if err := c.Commit("a2", "a", b2.Commitment()); err != nil {
		t.Fatalf("op after window expired: %v", err)
	}
}

func TestReputationDecay(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithRateLimit(10, time.Minute), WithReputation(0.5, 0.3))
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{AgentID: "a", SPIFFEID: "spiffe://swarmnet/a", Capabilities: []string{"bid"}}
	card.Sign(priv)
	if err := c.Register(card); err != nil {
		t.Fatal(err)
	}
	for _, auc := range []string{"r1", "r2", "r3"} {
		if err := c.Open(auc, "bid"); err != nil {
			t.Fatal(err)
		}
	}

	violate := func(auc string) {
		bid := bidFor(t, auc, "a", 1, priv)
		if err := c.Commit(auc, "a", [32]byte{0xde, 0xad}); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != ErrCommitMismatch {
			t.Fatalf("violation: %v, want ErrCommitMismatch", err)
		}
	}

	violate("r1")
	if r := c.Reputation("a"); math.Abs(r-0.7) > 1e-9 {
		t.Fatalf("rep after first violation = %v, want 0.7", r)
	}
	violate("r2")
	if r := c.Reputation("a"); math.Abs(r-0.4) > 1e-9 {
		t.Fatalf("rep after second violation = %v, want 0.4", r)
	}
	// Below the 0.5 floor: rejected outright.
	bid := bidFor(t, "r3", "a", 1, priv)
	if err := c.Commit("r3", "a", bid.Commitment()); err != ErrReputation {
		t.Fatalf("commit below rep floor: %v, want ErrReputation", err)
	}
	// Untouched agents keep full score.
	if r := c.Reputation("other"); r != 1 {
		t.Fatalf("default rep = %v, want 1", r)
	}
}

func TestReputationRecovery(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithRateLimit(10, time.Minute), WithReputation(0.5, 0.3), WithReputationRecovery(0.1))
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{AgentID: "a", SPIFFEID: "spiffe://swarmnet/a", Capabilities: []string{"bid"}}
	card.Sign(priv)
	if err := c.Register(card); err != nil {
		t.Fatal(err)
	}

	bid := bidFor(t, "r1", "a", 1, priv)
	if err := c.Open("r1", "bid"); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit("r1", "a", [32]byte{0xde, 0xad}); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(bid); err != ErrCommitMismatch {
		t.Fatalf("violation: %v, want ErrCommitMismatch", err)
	}
	if r := c.Reputation("a"); math.Abs(r-0.7) > 1e-9 {
		t.Fatalf("rep after violation = %v, want 0.7", r)
	}

	// Three clean ops on a fresh auction restore 0.3, capped at the rep map.
	if err := c.Open("r2", "bid"); err != nil {
		t.Fatal(err)
	}
	clean := bidFor(t, "r2", "a", 1, priv)
	if err := c.Commit("r2", "a", clean.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(clean); err != nil {
		t.Fatal(err)
	}
	clean2 := bidFor(t, "r2", "a", 2, priv) // second op-set via another auction
	if err := c.Open("r3", "bid"); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit("r3", "a", clean2.Commitment()); err != nil {
		t.Fatal(err)
	}
	if r := c.Reputation("a"); math.Abs(r-1.0) > 1e-9 {
		t.Fatalf("rep after clean ops = %v, want 1.0", r)
	}
}

func TestBoundSessionIdentity(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs := make([]ed25519.PrivateKey, 2)
	sessions := []*BoundSession{
		c.Session("spiffe://swarmnet/s0"),
		c.Session("spiffe://swarmnet/s1"),
	}
	for i := range privs {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("s%d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/s%d", i),
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if err := sessions[i].Register(card); err != nil {
			t.Fatal(err)
		}
	}

	// A session cannot register a card claiming a different SPIFFE identity.
	card := a2a.CapabilityCard{AgentID: "imp", SPIFFEID: "spiffe://swarmnet/s0", Capabilities: []string{"bid"}}
	card.Sign(privs[1])
	if err := sessions[1].Register(card); err != ErrPeerMismatch {
		t.Fatalf("cross-identity register: %v, want ErrPeerMismatch", err)
	}

	if err := c.Open("s", "bid"); err != nil {
		t.Fatal(err)
	}
	// A session cannot commit or reveal under another agent's identity.
	bid := bidFor(t, "s", "s0", 1, privs[0])
	if err := sessions[1].Commit("s", "s0", bid.Commitment()); err != ErrPeerMismatch {
		t.Fatalf("cross-identity commit: %v, want ErrPeerMismatch", err)
	}
	if err := sessions[0].Commit("s", "s0", bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := sessions[1].Reveal(bid); err != ErrPeerMismatch {
		t.Fatalf("cross-identity reveal: %v, want ErrPeerMismatch", err)
	}
	if err := sessions[0].Reveal(bid); err != nil {
		t.Fatal(err)
	}
}

// Dispatch = Commit + Reveal + Close per auction. Reports ns/op; the
// <15ms TASKS.md gate leaves orders of magnitude of headroom.
func BenchmarkDispatch(b *testing.B) {
	l := audit.New()
	c := NewCoordinator(l)
	privs := make([]ed25519.PrivateKey, 20)
	for i := range privs {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		privs[i] = priv
		card := a2a.CapabilityCard{
			AgentID:      fmt.Sprintf("agent-%02d", i),
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/agent-%02d", i),
			Capabilities: []string{"bid"},
			CostPerTask:  10 + float64(i),
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		auc := fmt.Sprintf("bench-%d", n)
		if err := c.Open(auc, "bid"); err != nil {
			b.Fatal(err)
		}
		for i, priv := range privs {
			bid := &a2a.TaskBid{AuctionID: auc, AgentID: fmt.Sprintf("agent-%02d", i), Price: 10 + float64(i)}
			bid.Sign(priv)
			if err := c.Commit(auc, bid.AgentID, bid.Commitment()); err != nil {
				b.Fatal(err)
			}
			if err := c.Reveal(bid); err != nil {
				b.Fatal(err)
			}
		}
		if _, err := c.Close(auc); err != nil {
			b.Fatal(err)
		}
	}
}
