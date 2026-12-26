package auction

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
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

func registerFleet(t *testing.T, c *Coordinator, n int) ([]ed25519.PrivateKey, []string) {
	t.Helper()
	privs := make([]ed25519.PrivateKey, n)
	agents := make([]string, n)
	for i := range privs {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		privs[i] = priv
		agents[i] = fmt.Sprintf("a%d", i)
		card := a2a.CapabilityCard{
			AgentID:      agents[i],
			SPIFFEID:     fmt.Sprintf("spiffe://swarmnet/%s", agents[i]),
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			t.Fatal(err)
		}
	}
	return privs, agents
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

func TestReopenStartsFresh(t *testing.T) {
	c, privs := setup(t, 2)
	if err := c.Open("r", "bid"); err != nil {
		t.Fatal(err)
	}
	bid := bidFor(t, "r", "a0", 1, privs[0])
	if err := c.Commit("r", bid.AgentID, bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(bid); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Close("r"); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("r", "bid"); err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	// The old round's reveal must not carry into the reopened auction.
	st := c.Status()
	for _, a := range st.Auctions {
		if a.ID == "r" && (a.Commits != 0 || a.Reveals != 0 || a.Result != nil) {
			t.Fatalf("stale round state carried into reopen: %+v", a)
		}
	}
	// The previous winner can bid again — a fresh round, not a dedup.
	bid2 := bidFor(t, "r", "a0", 5, privs[0])
	if err := c.Commit("r", bid2.AgentID, bid2.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(bid2); err != nil {
		t.Fatal(err)
	}
	res, err := c.Close("r")
	if err != nil {
		t.Fatal(err)
	}
	if res.WinnerID != "a0" || res.ClearingPrice != 5 || res.TotalBids != 1 {
		t.Fatalf("result = %+v", res)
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

// parseRevealEvent decodes a logged reveal payload:
// auctionID|'|'agentID|price8|eta8|nonce16|sig64.
func parseRevealEvent(t *testing.T, p []byte) (auc, agent string, price float64, sig []byte) {
	t.Helper()
	i := bytes.IndexByte(p, '|')
	if i < 0 || len(p) < 64+32 {
		t.Fatalf("malformed reveal payload %x", p)
	}
	auc = string(p[:i])
	rest := p[i+1:]
	sig = rest[len(rest)-64:]
	core := rest[:len(rest)-64]
	if len(core) < 32 {
		t.Fatalf("short reveal payload %x", p)
	}
	agent = string(core[:len(core)-32])
	price = math.Float64frombits(binary.LittleEndian.Uint64(core[len(core)-32:]))
	return
}

func TestAuctionReconstruction(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs, agents := registerFleet(t, c, 3)
	if err := c.Open("r", "bid"); err != nil {
		t.Fatal(err)
	}
	for i, priv := range privs {
		bid := bidFor(t, "r", agents[i], 10+float64(i), priv)
		if err := c.Commit("r", agents[i], bid.Commitment()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.Close("r")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Verify(); err != nil {
		t.Fatal(err)
	}

	// Reconstruct the outcome from log events alone — the audit trail must
	// be a complete source of truth, not a summary.
	type rv struct {
		agent string
		price float64
	}
	var revealed []rv
	var loggedResult string
	for _, ev := range l.Events() {
		switch ev.Type {
		case "reveal":
			auc, agent, price, _ := parseRevealEvent(t, ev.Payload)
			if auc == "r" {
				revealed = append(revealed, rv{agent, price})
			}
		case "result":
			loggedResult = string(ev.Payload)
		}
	}
	sort.Slice(revealed, func(i, j int) bool {
		if revealed[i].price == revealed[j].price {
			return revealed[i].agent < revealed[j].agent
		}
		return revealed[i].price < revealed[j].price
	})
	if len(revealed) != res.TotalBids {
		t.Fatalf("reconstructed %d bids, result claims %d", len(revealed), res.TotalBids)
	}
	if revealed[0].agent != res.WinnerID {
		t.Fatalf("reconstructed winner %s, result says %s", revealed[0].agent, res.WinnerID)
	}
	clearing := revealed[0].price
	if len(revealed) > 1 {
		clearing = revealed[1].price
	}
	if clearing != res.ClearingPrice {
		t.Fatalf("reconstructed clearing %v, result says %v", clearing, res.ClearingPrice)
	}
	if got := fmt.Sprintf("r|%s|%f|%d", res.WinnerID, res.ClearingPrice, res.TotalBids); got != loggedResult {
		t.Fatalf("logged result %q != returned result %q", loggedResult, got)
	}
}

func TestNoPrematureBidLeak(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs, agents := registerFleet(t, c, 2)
	if err := c.Open("leak", "bid"); err != nil {
		t.Fatal(err)
	}
	bids := make([]*a2a.TaskBid, 2)
	for i, priv := range privs {
		bids[i] = bidFor(t, "leak", agents[i], 97.5+float64(i)*13.25, priv)
		if err := c.Commit("leak", agents[i], bids[i].Commitment()); err != nil {
			t.Fatal(err)
		}
	}
	// Before any reveal, no log payload may contain a bid's price bits.
	for _, ev := range l.Events() {
		for _, bid := range bids {
			var pb [8]byte
			binary.LittleEndian.PutUint64(pb[:], math.Float64bits(bid.Price))
			if bytes.Contains(ev.Payload, pb[:]) {
				t.Fatalf("price of %s present in %q event before reveal", bid.AgentID, ev.Type)
			}
		}
	}
	// After reveal, the winner's bid IS in the log (non-repudiation).
	if err := c.Reveal(bids[0]); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range l.Events() {
		if ev.Type == "reveal" && bytes.Contains(ev.Payload, bids[0].Signature) {
			found = true
		}
	}
	if !found {
		t.Fatal("revealed bid signature absent from log")
	}
}

func TestNonRepudiation(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs, agents := registerFleet(t, c, 2)
	cards := map[string]a2a.CapabilityCard{}
	if err := c.Open("nr", "bid"); err != nil {
		t.Fatal(err)
	}
	for i, priv := range privs {
		bid := bidFor(t, "nr", agents[i], 5+float64(i), priv)
		if err := c.Commit("nr", agents[i], bid.Commitment()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != nil {
			t.Fatal(err)
		}
		cards[agents[i]] = c.cards[agents[i]]
	}
	// Every logged reveal must carry a signature that verifies against the
	// claimed agent's registered key — repudiation is cryptographically
	// impossible.
	count := 0
	for _, ev := range l.Events() {
		if ev.Type != "reveal" {
			continue
		}
		auc, agent, price, sig := parseRevealEvent(t, ev.Payload)
		if auc != "nr" {
			continue
		}
		count++
		rebuilt := &a2a.TaskBid{AuctionID: auc, AgentID: agent, Price: price}
		copy(rebuilt.Nonce[:], ev.Payload[len(auc)+1+len(agent)+16:len(auc)+1+len(agent)+32])
		rebuilt.Signature = sig
		card := cards[agent]
		if !rebuilt.Verify(&card) {
			t.Fatalf("logged reveal for %s fails signature check", agent)
		}
	}
	if count != 2 {
		t.Fatalf("expected 2 logged reveals, got %d", count)
	}
}

func TestBidIdentityBinding(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs, agents := registerFleet(t, c, 2)
	if err := c.Open("bind", "bid"); err != nil {
		t.Fatal(err)
	}
	// Bid claims agent 0 but is signed by agent 1's key.
	forged := bidFor(t, "bind", agents[0], 5, privs[1])
	if err := c.Commit("bind", agents[0], forged.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(forged); err != ErrBadBidSig {
		t.Fatalf("forged-identity reveal: %v, want ErrBadBidSig", err)
	}
}

func TestTenantIsolation(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithTrustDomain("swarmnet"))
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	// Foreign trust domain cannot register — directly or through a session.
	foreign := a2a.CapabilityCard{AgentID: "x", SPIFFEID: "spiffe://other.org/x", Capabilities: []string{"bid"}}
	foreign.Sign(priv)
	if err := c.Register(foreign); err != ErrBadSPIFFE {
		t.Fatalf("foreign register: %v, want ErrBadSPIFFE", err)
	}
	if err := c.Session("spiffe://other.org/x").Register(foreign); err != ErrBadSPIFFE {
		t.Fatalf("foreign session register: %v, want ErrBadSPIFFE", err)
	}

	// Same trust domain registers and operates normally.
	local := a2a.CapabilityCard{AgentID: "a", SPIFFEID: "spiffe://swarmnet/a", Capabilities: []string{"bid"}}
	local.Sign(priv)
	if err := c.Session("spiffe://swarmnet/a").Register(local); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("t", "bid"); err != nil {
		t.Fatal(err)
	}
	bid := bidFor(t, "t", "a", 5, priv)
	if err := c.Session("spiffe://swarmnet/a").Commit("t", "a", bid.Commitment()); err != nil {
		t.Fatal(err)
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

func TestSessionLifecycleBinding(t *testing.T) {
	c := NewCoordinator(audit.New())
	s0 := c.Session("spiffe://swarmnet/s0")
	s1 := c.Session("spiffe://swarmnet/s1")

	// Wire-opened auctions may only be closed by the opener or an admin.
	if err := s0.Open("lc", "bid"); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.Close("lc"); err != ErrPeerMismatch {
		t.Fatalf("non-opener close: %v, want ErrPeerMismatch", err)
	}
	if _, err := s0.Close("lc"); err == nil || err != ErrNoBids {
		t.Fatalf("opener close should reach settlement: %v", err)
	}

	// Admins can close someone else's auction.
	c2 := NewCoordinator(audit.New(), WithAdmins("spiffe://swarmnet/admin"))
	opener := c2.Session("spiffe://swarmnet/s0")
	admin := c2.Session("spiffe://swarmnet/admin")
	if err := opener.Open("lc2", "bid"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Close("lc2"); err != ErrNoBids {
		t.Fatalf("admin close should reach settlement: %v", err)
	}
}

// Admin-gated peer rotation: grant/revoke mutate the relay allowlist at
// runtime, transitions are audit-logged, and Restore replays them in order
// so the final allowlist survives crash recovery.
func TestPeerRotation(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithAdmins("spiffe://swarmnet/ops"))
	admin := c.Session("spiffe://swarmnet/ops")
	agent := c.Session("spiffe://swarmnet/a0")
	peerB := "spiffe://org-b/coord-b"

	if err := agent.GrantPeer(peerB); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin grant: %v, want ErrNotAdmin", err)
	}
	if err := agent.RevokePeer(peerB); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin revoke: %v, want ErrNotAdmin", err)
	}
	if err := admin.GrantPeer("not-a-spiffe"); !errors.Is(err, ErrBadSPIFFE) {
		t.Fatalf("bad SPIFFE grant: %v, want ErrBadSPIFFE", err)
	}

	if err := admin.GrantPeer(peerB); err != nil {
		t.Fatal(err)
	}
	if !c.IsPeer(peerB) {
		t.Fatal("granted peer not authorized")
	}
	// Granted, the peer clears the relay allowlist gate and fails deeper —
	// on entry validation — not with ErrNotPeer.
	psess := c.Session(peerB)
	if err := psess.Relay(RelayEntry{}); errors.Is(err, ErrNotPeer) {
		t.Fatal("granted peer still rejected by relay gate")
	}

	if err := admin.RevokePeer(peerB); err != nil {
		t.Fatal(err)
	}
	if c.IsPeer(peerB) {
		t.Fatal("revoked peer still authorized")
	}
	if err := psess.Relay(RelayEntry{}); !errors.Is(err, ErrNotPeer) {
		t.Fatalf("revoked peer relay: %v, want ErrNotPeer", err)
	}

	// Replay: grant then revoke leaves the peer unauthorized.
	// The restored coordinator appends to the same log it replayed —
	// the daemon's real restore pattern.
	c2 := NewCoordinator(l)
	if err := c2.Restore(l); err != nil {
		t.Fatal(err)
	}
	if c2.IsPeer(peerB) {
		t.Fatal("restored coordinator kept revoked peer")
	}

	// Re-grant ends the log with the peer authorized — restore must agree.
	if err := admin.GrantPeer(peerB); err != nil {
		t.Fatal(err)
	}
	c3 := NewCoordinator(audit.New())
	if err := c3.Restore(l); err != nil {
		t.Fatal(err)
	}
	if !c3.IsPeer(peerB) {
		t.Fatal("restored coordinator lost granted peer")
	}
}

// Relay accounting: admitted relayed entries are counted per peer and
// surfaced through Status().Federation for operator observability.
func TestFederationStatus(t *testing.T) {
	c := NewCoordinator(audit.New())
	peerB := "spiffe://org-b/coord-b"
	if err := c.GrantPeer(peerB); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("f", "bid"); err != nil {
		t.Fatal(err)
	}

	// Relay one valid entry through peer B's session — the card must live
	// in the peer's own trust domain.
	_, privB, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cardB := a2a.CapabilityCard{
		AgentID:      "b0",
		SPIFFEID:     "spiffe://org-b/agent-b0",
		Capabilities: []string{"bid"},
	}
	cardB.Sign(privB)
	bid := bidFor(t, "f", "b0", 12, privB)
	psess := c.Session(peerB)
	if err := psess.Relay(RelayEntry{Card: cardB, Commit: bid.Commitment(), Bid: bid}); err != nil {
		t.Fatal(err)
	}
	c.MergeReputation(map[string]float64{"b0": 0.5})

	st := c.Status()
	if len(st.Federation.Peers) != 1 || st.Federation.Peers[0].SPIFFEID != peerB {
		t.Fatalf("federation peers = %+v", st.Federation.Peers)
	}
	if st.Federation.Peers[0].Relays != 1 {
		t.Fatalf("relay count = %d, want 1", st.Federation.Peers[0].Relays)
	}
	if st.Federation.RepMerges != 1 {
		t.Fatalf("rep merges = %d, want 1", st.Federation.RepMerges)
	}

	// Counters survive restore: the audit log is the source of truth.
	c2 := NewCoordinator(audit.New(), WithFederatedPeers(peerB))
	if err := c2.Restore(c.Log); err != nil {
		t.Fatal(err)
	}
	st2 := c2.Status()
	if len(st2.Federation.Peers) != 1 || st2.Federation.Peers[0].Relays != 1 || st2.Federation.RepMerges != 1 {
		t.Fatalf("restored federation = %+v", st2.Federation)
	}
}

// Cancel retires an open auction without settlement: commits/reveals are
// dropped, the open cap is freed, settled auctions cannot be cancelled.
func TestCancelAuction(t *testing.T) {
	c, privs := setup(t, 2)
	if err := c.Open("a1", ""); err != nil {
		t.Fatal(err)
	}
	bid := bidFor(t, "a1", "a0", 7, privs[0])
	if err := c.Commit("a1", bid.AgentID, bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Cancel("a1"); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	for _, a := range st.Auctions {
		if a.ID == "a1" {
			t.Fatalf("cancelled auction still listed: %+v", a)
		}
	}
	if err := c.Cancel("a1"); !errors.Is(err, ErrAuctionNotOpen) {
		t.Fatalf("re-cancel: want ErrAuctionNotOpen, got %v", err)
	}
	// An empty auction is unclosable (ErrNoBids) but cancellable — cancel
	// is the only way to retire it.
	if err := c.Open("a2", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Close("a2"); !errors.Is(err, ErrNoBids) {
		t.Fatalf("empty close: want ErrNoBids, got %v", err)
	}
	if err := c.Cancel("a2"); err != nil {
		t.Fatal(err)
	}
	// Settled auctions cannot be cancelled — results stand.
	if err := c.Open("a3", ""); err != nil {
		t.Fatal(err)
	}
	b := bidFor(t, "a3", "a1", 3, privs[1])
	if err := c.Commit("a3", b.AgentID, b.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(b); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Close("a3"); err != nil {
		t.Fatal(err)
	}
	if err := c.Cancel("a3"); !errors.Is(err, ErrAuctionClosed) && !errors.Is(err, ErrAuctionNotOpen) {
		t.Fatalf("settled cancel should fail, got %v", err)
	}
}

// Cancel frees the open-auction cap so a full board drains without settles.
func TestCancelFreesOpenCap(t *testing.T) {
	c, _ := setup(t, 1)
	c.maxOpen = 1
	if err := c.Open("cap", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("cap2", ""); !errors.Is(err, ErrThrottle) {
		t.Fatalf("want ErrThrottle, got %v", err)
	}
	if err := c.Cancel("cap"); err != nil {
		t.Fatal(err)
	}
	if err := c.Open("cap2", ""); err != nil {
		t.Fatalf("cancel did not free cap: %v", err)
	}
}

// An auction past its deadline expires on the next op touching it:
// commits and reveals are dropped, the open-cap slot is freed, and the
// ID may be reopened as a fresh round. The deadline is recorded in the
// open audit record so replay reproduces it (ADR 0011).
func TestAuctionTTL(t *testing.T) {
	c, privs := setup(t, 2)
	if err := c.OpenTTL("a-ttl", "", 25*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Auctions[0].Deadline == nil {
		t.Fatal("status: deadline not exposed")
	}
	time.Sleep(40 * time.Millisecond)
	bid := bidFor(t, "a-ttl", "a0", 7, privs[0])
	if err := c.Commit("a-ttl", bid.AgentID, bid.Commitment()); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("commit past deadline: want ErrAuctionExpired, got %v", err)
	}
	for _, a := range c.Status().Auctions {
		if a.ID == "a-ttl" {
			t.Fatalf("expired auction still listed: %+v", a)
		}
	}
	if _, err := c.Close("a-ttl"); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("close past deadline: want ErrAuctionExpired, got %v", err)
	}

	// Expired IDs reopen as a fresh round — same as cancel semantics.
	if err := c.Open("a-ttl", ""); err != nil {
		t.Fatalf("reopen after expiry: %v", err)
	}

	// Sweep retires silent auctions without waiting for a touch.
	if err := c.OpenTTL("a-sweep", "", 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if n := c.SweepAuctions(); n != 1 {
		t.Fatalf("swept %d, want 1", n)
	}
	if err := c.Cancel("a-sweep"); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("cancel swept auction: want ErrAuctionExpired, got %v", err)
	}
}

// The coordinator-default TTL applies to Open; settled auctions are
// terminal and never expire.
func TestAuctionTTLDefaultAndSettled(t *testing.T) {
	c := NewCoordinator(audit.New(), WithAuctionTTL(15*time.Millisecond))
	ps, _ := registerFleet(t, c, 2)
	if err := c.Open("a-dflt", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	if err := c.Commit("a-dflt", "a0", [32]byte{1}); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("default TTL: want ErrAuctionExpired, got %v", err)
	}
	// A settled auction outlives its deadline — results are terminal.
	if err := c.OpenTTL("a-settle", "", 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	b := bidFor(t, "a-settle", "a0", 5, ps[0])
	if err := c.Commit("a-settle", b.AgentID, b.Commitment()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reveal(b); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Close("a-settle"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if n := c.SweepAuctions(); n != 0 {
		t.Fatalf("settled auction swept: %d", n)
	}
	if _, err := c.Close("a-settle"); !errors.Is(err, ErrAuctionClosed) {
		t.Fatalf("settled close: want ErrAuctionClosed, got %v", err)
	}
}

// The deadline rides in the open audit record, so a restored coordinator
// expires the same auctions at the same instant — and a replayed
// expire event keeps the auction retired.
func TestAuctionTTLRestore(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l, WithAuctionTTL(15*time.Millisecond))
	registerFleet(t, c, 1)
	if err := c.Open("a-1", ""); err != nil {
		t.Fatal(err)
	}
	// The restored coordinator appends to the same log it replayed —
	// the daemon's real restore pattern.
	c2 := NewCoordinator(l)
	if err := c2.Restore(l); err != nil {
		t.Fatal(err)
	}
	st := c2.Status()
	if len(st.Auctions) != 1 || st.Auctions[0].Deadline == nil {
		t.Fatalf("restored deadline missing: %+v", st.Auctions)
	}
	time.Sleep(25 * time.Millisecond)
	if err := c2.Commit("a-1", "a0", [32]byte{2}); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("restored expiry: want ErrAuctionExpired, got %v", err)
	}
	// The expire transition itself replays: a second restore sees the
	// auction as expired, not open.
	c3 := NewCoordinator(audit.New())
	if err := c3.Restore(l); err != nil {
		t.Fatal(err)
	}
	if err := c3.Commit("a-1", "a0", [32]byte{3}); !errors.Is(err, ErrAuctionExpired) {
		t.Fatalf("replayed expire: want ErrAuctionExpired, got %v", err)
	}
}

// Registration is capped by WithMaxAgents: fresh identities are
// rejected at the cap (register-flooding bypasses per-agent rate
// limits since each new SPIFFE identity gets a fresh budget), while
// re-registering an existing agent is an update, not a new slot.
func TestMaxAgents(t *testing.T) {
	c := NewCoordinator(audit.New(), WithMaxAgents(2))
	privs, agents := registerFleet(t, c, 2)

	// A third fresh identity is throttled.
	_, priv3, _ := ed25519.GenerateKey(rand.Reader)
	card3 := a2a.CapabilityCard{
		AgentID:  "a2",
		SPIFFEID: "spiffe://swarmnet/a2",
	}
	card3.Sign(priv3)
	if err := c.Register(card3); !errors.Is(err, ErrThrottle) {
		t.Fatalf("third register: %v, want ErrThrottle", err)
	}

	// Re-registering an existing agent is an update, allowed at cap.
	card1 := a2a.CapabilityCard{
		AgentID:      agents[0],
		SPIFFEID:     "spiffe://swarmnet/" + agents[0],
		Capabilities: []string{"bid", "store"},
	}
	card1.Sign(privs[0])
	if err := c.Register(card1); err != nil {
		t.Fatalf("re-register existing: %v", err)
	}
}
