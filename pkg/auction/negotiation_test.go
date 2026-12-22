package auction

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func offerFor(t *testing.T, neg, agent string, round int, price float64, priv ed25519.PrivateKey) *a2a.Offer {
	t.Helper()
	o := &a2a.Offer{
		NegotiationID: neg,
		Round:         round,
		AgentID:       agent,
		Price:         price,
	}
	o.Sign(priv)
	return o
}

// Full round-trip: initiator opens, both parties alternate signed offers,
// and the responder's standing offer is accepted by the initiator.
func TestNegotiationRoundTrip(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 3)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if err := sb.Offer(offerFor(t, "n1", agents[1], 1, 85, privs[1])); err != nil {
		t.Fatal(err)
	}
	ag, err := sa.Accept("n1")
	if err != nil {
		t.Fatal(err)
	}
	if ag.Price != 85 || ag.InitiatorID != agents[0] || ag.ResponderID != agents[1] || ag.Rounds != 2 {
		t.Fatalf("agreement = %+v", ag)
	}
	// Terminal: nothing more may happen.
	if err := sb.Offer(offerFor(t, "n1", agents[1], 2, 80, privs[1])); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("post-agreement offer: %v, want ErrNegNotOpen", err)
	}
}

// Turn enforcement: the responder can't offer before the initiator, a
// third party can't inject offers or accept, and round numbers are pinned.
func TestNegotiationTurns(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 3)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")
	sc := c.Session("spiffe://swarmnet/a2")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	// Responder out of turn.
	if err := sb.Offer(offerFor(t, "n1", agents[1], 0, 90, privs[1])); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("responder first offer: %v, want ErrNotYourTurn", err)
	}
	// Outsider can't offer or accept.
	if err := sc.Offer(offerFor(t, "n1", agents[2], 0, 90, privs[2])); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("outsider offer: %v, want ErrNotYourTurn", err)
	}
	if _, err := sc.Accept("n1"); !errors.Is(err, ErrNotParty) {
		t.Fatalf("outsider accept: %v, want ErrNotParty", err)
	}
	// Accept with no standing offer fails.
	if _, err := sa.Accept("n1"); !errors.Is(err, ErrNoStandingOffer) {
		t.Fatalf("early accept: %v, want ErrNoStandingOffer", err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	// Skipped round number rejected.
	if err := sb.Offer(offerFor(t, "n1", agents[1], 7, 85, privs[1])); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("skipped-round offer: %v, want ErrNotYourTurn", err)
	}
	// The offer's author can't accept their own proposal.
	if _, err := sa.Accept("n1"); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("self-accept: %v, want ErrNotYourTurn", err)
	}
}

// A forged offer signature is rejected and penalizes the signing agent's
// reputation — same violation accounting as forged bids.
func TestNegotiationBadSig(t *testing.T) {
	c := NewCoordinator(audit.New(), WithReputation(1.0, 0.5))
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	// Sign with the wrong key: attribution is a0 but the signature is b's.
	o := offerFor(t, "n1", agents[0], 0, 100, privs[1])
	if err := sa.Offer(o); !errors.Is(err, ErrBadOfferSig) {
		t.Fatalf("forged offer: %v, want ErrBadOfferSig", err)
	}
	if r := c.reputation(agents[0]); r >= 1.0 {
		t.Fatalf("no reputation penalty: rep = %v", r)
	}
}

// Decline is terminal and available to either party at any point.
func TestNegotiationDecline(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if err := sb.Decline("n1"); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("accept after decline: %v, want ErrNegNotOpen", err)
	}

	// Reopening a terminal negotiation starts a fresh session.
	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 60, privs[0])); err != nil {
		t.Fatal(err)
	}
}

// The round cap bounds the session: after maxNegRounds offers the
// negotiation expires and neither party can continue.
func TestNegotiationExpiry(t *testing.T) {
	c := NewCoordinator(audit.New(), WithMaxNegRounds(2))
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if err := sb.Offer(offerFor(t, "n1", agents[1], 1, 90, privs[1])); !errors.Is(err, ErrNegExpired) {
		t.Fatalf("cap offer: %v, want ErrNegExpired", err)
	}
	if _, err := sa.Accept("n1"); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("accept after expiry: %v, want ErrNegNotOpen", err)
	}
}

// The audit log is the source of truth: an open negotiation, its rounds,
// and a terminal agreement all rebuild identically on Restore.
func TestNegotiationRestore(t *testing.T) {
	l := audit.New()
	c := NewCoordinator(l)
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if err := sb.Offer(offerFor(t, "n1", agents[1], 1, 80, privs[1])); err != nil {
		t.Fatal(err)
	}
	if _, err := sa.Accept("n1"); err != nil {
		t.Fatal(err)
	}

	c2 := NewCoordinator(audit.New())
	if err := c2.Restore(l); err != nil {
		t.Fatal(err)
	}
	st := c2.Status()
	if len(st.Negotiations) != 1 {
		t.Fatalf("negotiations = %+v", st.Negotiations)
	}
	got := st.Negotiations[0]
	if got.State != "agreed" || got.Rounds != 2 || got.Agreement == nil || got.Agreement.Price != 80 {
		t.Fatalf("restored negotiation = %+v", got)
	}
}
