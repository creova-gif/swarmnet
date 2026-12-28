package auction

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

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

func attestFor(neg, peer string, priv ed25519.PrivateKey) *a2a.Attestation {
	a := &a2a.Attestation{NegotiationID: neg, Peer: peer}
	a.Sign(priv)
	return a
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

// A negotiation opened toward a bare SPIFFE ID has a pending responder:
// the agent identity binds on its first offer, which must come from a
// card in that SPIFFE identity.
func TestPendingResponder(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")

	// a1 is registered but we open toward its SPIFFE — pending bind.
	if err := sa.OpenNegotiation("n1", "spiffe://swarmnet/a1", "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	sb := c.Session("spiffe://swarmnet/a1")
	if err := sb.Offer(offerFor(t, "n1", agents[1], 1, 85, privs[1])); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Negotiations) != 1 || st.Negotiations[0].Responder != agents[1] {
		t.Fatalf("responder not bound: %+v", st.Negotiations)
	}
	ag, err := sa.Accept("n1")
	if err != nil {
		t.Fatal(err)
	}
	if ag.ResponderID != agents[1] {
		t.Fatalf("agreement responder = %q", ag.ResponderID)
	}
}

// A pending responder whose card lacks the required capability is
// rejected at bind time, not at open time.
func TestPendingResponderCapability(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	// agent with no "translate" capability
	_, priv2, _ := ed25519.GenerateKey(rand.Reader)
	card := a2a.CapabilityCard{AgentID: "x0", SPIFFEID: "spiffe://swarmnet/x0", Capabilities: []string{"summarize"}}
	card.Sign(priv2)
	if err := c.Register(card); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n1", "spiffe://swarmnet/x0", "translate"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	sx := c.Session("spiffe://swarmnet/x0")
	o := &a2a.Offer{NegotiationID: "n1", Round: 1, AgentID: "x0", Price: 90}
	o.Sign(priv2)
	if err := sx.Offer(o); !errors.Is(err, ErrMissingCapability) {
		t.Fatalf("want ErrMissingCapability, got %v", err)
	}
}

// Federated offer relay: a peer coordinator injects the responder's card
// + signed offer into a pending negotiation; the card registers on
// arrival and the offer binds the responder identity.
func TestNegRelayOffer(t *testing.T) {
	c := NewCoordinator(audit.New(), WithFederatedPeers("spiffe://org-b/coord-b"))
	privs, agents := registerFleet(t, c, 1)
	sa := c.Session("spiffe://swarmnet/a0")

	if err := sa.OpenNegotiation("n1", "spiffe://org-b/b0", "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	// The responder's card+offer arrive via the peer session — b0 never
	// registered on this coordinator.
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	cardB := a2a.CapabilityCard{AgentID: "b0", SPIFFEID: "spiffe://org-b/b0", Capabilities: []string{"bid"}}
	cardB.Sign(privB)
	o := &a2a.Offer{NegotiationID: "n1", Round: 1, AgentID: "b0", Price: 85}
	o.Sign(privB)
	peerSess := c.Session("spiffe://org-b/coord-b")
	if err := peerSess.RelayOffer(NegOfferEntry{Card: cardB, Offer: o}); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Negotiations[0].Responder != "b0" {
		t.Fatalf("responder not bound via relay: %+v", st.Negotiations[0])
	}
	if st.Federation.Peers[0].Relays != 1 {
		t.Fatalf("relay not counted: %+v", st.Federation)
	}
	ag, err := sa.Accept("n1")
	if err != nil {
		t.Fatal(err)
	}
	if ag.ResponderID != "b0" || ag.Price != 85 {
		t.Fatalf("bad agreement: %+v", ag)
	}
	// A peer may not inject offers for the wrong domain.
	_, privC, _ := ed25519.GenerateKey(rand.Reader)
	cardC := a2a.CapabilityCard{AgentID: "c0", SPIFFEID: "spiffe://org-c/c0", Capabilities: []string{"bid"}}
	cardC.Sign(privC)
	o2 := &a2a.Offer{NegotiationID: "n1", Round: 2, AgentID: "c0", Price: 1}
	o2.Sign(privC)
	if err := peerSess.RelayOffer(NegOfferEntry{Card: cardC, Offer: o2}); !errors.Is(err, ErrBadSPIFFE) && !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("cross-domain relay should fail, got %v", err)
	}
	// Non-peer sessions cannot relay.
	agentSess := c.Session("spiffe://swarmnet/a0")
	if err := agentSess.RelayOffer(NegOfferEntry{Card: cardB, Offer: o}); !errors.Is(err, ErrNotPeer) {
		t.Fatalf("want ErrNotPeer, got %v", err)
	}
}

// OutboundOffer validates an offer destined for a remote negotiation: the
// session's registered agent must author it, the signature must verify,
// and the returned entry carries the card so the remote host can admit it.
func TestOutboundOffer(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	o := offerFor(t, "n-remote", agents[0], 0, 100, privs[0])
	e, err := sa.OutboundOffer("spiffe://org-b/coord-b", o)
	if err != nil {
		t.Fatal(err)
	}
	if e.Card.AgentID != agents[0] || e.Offer != o {
		t.Fatalf("entry = %+v", e)
	}
	// Wrong author for the session identity.
	o2 := offerFor(t, "n-remote", agents[1], 0, 100, privs[1])
	if _, err := sa.OutboundOffer("spiffe://org-b/coord-b", o2); !errors.Is(err, ErrBadOfferSig) {
		t.Fatalf("foreign offer: want ErrBadOfferSig, got %v", err)
	}
	// Forged signature on own card.
	o3 := offerFor(t, "n-remote", agents[0], 0, 100, privs[0])
	o3.Signature[0] ^= 0xff
	if _, err := sa.OutboundOffer("spiffe://org-b/coord-b", o3); !errors.Is(err, ErrBadOfferSig) {
		t.Fatalf("forged offer: want ErrBadOfferSig, got %v", err)
	}
	// Malformed host.
	if _, err := sa.OutboundOffer("not-a-spiffe", o); !errors.Is(err, ErrBadSPIFFE) {
		t.Fatalf("bad host: want ErrBadSPIFFE, got %v", err)
	}
	// Any registered identity may lodge an offer — the courier path is a
	// service, not a privilege.
	o4 := offerFor(t, "n-remote", agents[1], 1, 90, privs[1])
	if _, err := sb.OutboundOffer("spiffe://org-b/coord-b", o4); err != nil {
		t.Fatalf("responder lodge: %v", err)
	}
}

// A negotiation past its deadline expires on the next op to touch it —
// same terminal state as the round cap, driven by wall clock. The
// deadline lives in the neg-open audit record, so replay reproduces it.
func TestNegotiationTTL(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiationTTL("n-ttl", agents[1], "bid", 25*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n-ttl", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := sb.Offer(offerFor(t, "n-ttl", agents[1], 1, 85, privs[1])); !errors.Is(err, ErrNegExpired) {
		t.Fatalf("offer past deadline: want ErrNegExpired, got %v", err)
	}
	st := c.Status()
	if st.Negotiations[0].State != "expired" {
		t.Fatalf("state = %s", st.Negotiations[0].State)
	}

	// Sweep retires silent negotiations without waiting for a touch.
	if err := sa.OpenNegotiationTTL("n-ttl2", agents[1], "bid", 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if n := c.SweepNegotiations(); n != 1 {
		t.Fatalf("swept %d, want 1", n)
	}
	for _, info := range c.Status().Negotiations {
		if info.ID == "n-ttl2" && info.State != "expired" {
			t.Fatalf("n-ttl2 state = %s", info.State)
		}
	}

	// The deadline bounds the whole session: an agreed negotiation that
	// never settles expires too — it holds a -max-neg slot, so silent
	// execution can't leak it.
	if err := sa.OpenNegotiationTTL("n-ttl3", agents[1], "bid", 500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n-ttl3", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n-ttl3"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if err := sb.Settle("n-ttl3", nil); !errors.Is(err, ErrNegExpired) {
		t.Fatalf("settle past deadline: want ErrNegExpired, got %v", err)
	}
	for _, info := range c.Status().Negotiations {
		if info.ID == "n-ttl3" && info.State != "expired" {
			t.Fatalf("n-ttl3 state = %s", info.State)
		}
	}
}

// Settlement: an agreed negotiation transitions to settled only after
// BOTH parties attest execution. Unilateral attestation is recorded and
// visible in status but the state stays "agreed" — evidence in a
// dispute. Settle is party-gated, requires the agreed state, is
// idempotent per party, and is terminal once both attest.
func TestNegotiationSettle(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 3)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")
	outsider := c.Session("spiffe://swarmnet/a2")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	// Settle before agreement is rejected.
	if err := sa.Settle("n1", nil); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("settle pre-agreement: %v, want ErrNegNotOpen", err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); err != nil {
		t.Fatal(err)
	}
	// Non-party can't attest.
	if err := outsider.Settle("n1", nil); !errors.Is(err, ErrNotParty) {
		t.Fatalf("outsider settle: %v, want ErrNotParty", err)
	}
	// A forged attestation (wrong key / wrong peer) is rejected.
	forged := attestFor("n1", "spiffe://swarmnet/a1", privs[0])
	if err := sb.Settle("n1", forged); !errors.Is(err, ErrBadAttestSig) {
		t.Fatalf("forged settle: %v, want ErrBadAttestSig", err)
	}
	misclaimed := attestFor("n1", "spiffe://swarmnet/a0", privs[0])
	if err := sb.Settle("n1", misclaimed); !errors.Is(err, ErrBadAttestSig) {
		t.Fatalf("misclaimed settle: %v, want ErrBadAttestSig", err)
	}
	// First signed attestation records but doesn't settle.
	if err := sb.Settle("n1", attestFor("n1", "spiffe://swarmnet/a1", privs[1])); err != nil {
		t.Fatal(err)
	}
	if got := negStateOf(t, c, "n1"); got != "agreed" {
		t.Fatalf("after one attestation state = %q, want agreed", got)
	}
	if by := settledBy(t, c, "n1"); len(by) != 1 || by[0] != "spiffe://swarmnet/a1" {
		t.Fatalf("settled_by = %v", by)
	}
	// The signed attestation is exposed for third-party proof.
	atts := attestationsOf(t, c, "n1")
	if len(atts) != 1 || !atts[0].Verify(cardOf(t, c, agents[1])) {
		t.Fatalf("attestations = %+v", atts)
	}
	// Idempotent re-attestation.
	if err := sb.Settle("n1", attestFor("n1", "spiffe://swarmnet/a1", privs[1])); err != nil {
		t.Fatal(err)
	}
	// Second signed attestation settles.
	if err := sa.Settle("n1", attestFor("n1", "spiffe://swarmnet/a0", privs[0])); err != nil {
		t.Fatal(err)
	}
	if got := negStateOf(t, c, "n1"); got != "settled" {
		t.Fatalf("state = %q, want settled", got)
	}
	// Terminal: further settle and offers rejected.
	if err := sa.Settle("n1", nil); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("settle post-settlement: %v, want ErrNegNotOpen", err)
	}
	if err := sb.Offer(offerFor(t, "n1", agents[1], 1, 80, privs[1])); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("post-settlement offer: %v, want ErrNegNotOpen", err)
	}
}

// Attestations survive a crash: replaying the audit log reconstructs
// the attestation set and the settled state.
func TestNegotiationSettleRestore(t *testing.T) {
	log := audit.New()
	c := NewCoordinator(log)
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); err != nil {
		t.Fatal(err)
	}
	if err := sb.Settle("n1", attestFor("n1", "spiffe://swarmnet/a1", privs[1])); err != nil {
		t.Fatal(err)
	}
	if err := sa.Settle("n1", attestFor("n1", "spiffe://swarmnet/a0", privs[0])); err != nil {
		t.Fatal(err)
	}

	c2 := NewCoordinator(audit.New())
	if err := c2.Restore(log); err != nil {
		t.Fatal(err)
	}
	if got := negStateOf(t, c2, "n1"); got != "settled" {
		t.Fatalf("restored state = %q, want settled", got)
	}
	if by := settledBy(t, c2, "n1"); len(by) != 2 {
		t.Fatalf("restored settled_by = %v", by)
	}
	atts := attestationsOf(t, c2, "n1")
	if len(atts) != 2 {
		t.Fatalf("restored attestations = %+v", atts)
	}
	for _, att := range atts {
		agent := "a0"
		if att.Peer == "spiffe://swarmnet/a1" {
			agent = "a1"
		}
		if !att.Verify(cardOf(t, c2, agent)) {
			t.Fatalf("restored attestation for %s fails verify", att.Peer)
		}
	}
}

// Dispute: either party may formally contest an agreed negotiation.
// Terminal — preserves attestation evidence (SettledBy/Attestations),
// blocks further ops, and replays through Restore.
func TestNegotiationDispute(t *testing.T) {
	c := NewCoordinator(audit.New())
	privs, agents := registerFleet(t, c, 3)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")
	outsider := c.Session("spiffe://swarmnet/a2")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	// Dispute before agreement is rejected.
	if err := sa.Dispute("n1", "premature"); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("dispute pre-agreement: %v, want ErrNegNotOpen", err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); err != nil {
		t.Fatal(err)
	}
	// Non-party can't dispute.
	if err := outsider.Dispute("n1", "not my deal"); !errors.Is(err, ErrNotParty) {
		t.Fatalf("outsider dispute: %v, want ErrNotParty", err)
	}
	// One party attests, then the other disputes the execution.
	if err := sb.Settle("n1", attestFor("n1", "spiffe://swarmnet/a1", privs[1])); err != nil {
		t.Fatal(err)
	}
	if err := sa.Dispute("n1", "delivered late"); err != nil {
		t.Fatal(err)
	}
	if got := negStateOf(t, c, "n1"); got != "disputed" {
		t.Fatalf("state = %q, want disputed", got)
	}
	// Evidence survives: the attestation is still in status.
	st := c.Status()
	var info *NegotiationInfo
	for i := range st.Negotiations {
		if st.Negotiations[i].ID == "n1" {
			info = &st.Negotiations[i]
		}
	}
	if info == nil || info.DisputedBy != "spiffe://swarmnet/a0" || info.DisputeReason != "delivered late" {
		t.Fatalf("dispute info = %+v", info)
	}
	if len(info.SettledBy) != 1 || len(info.Attestations) != 1 {
		t.Fatalf("evidence lost: settled_by=%v attestations=%v", info.SettledBy, info.Attestations)
	}
	// Terminal: no further ops.
	if err := sb.Settle("n1", nil); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("settle post-dispute: %v, want ErrNegNotOpen", err)
	}
	if err := sa.Dispute("n1", "again"); !errors.Is(err, ErrNegNotOpen) {
		t.Fatalf("re-dispute: %v, want ErrNegNotOpen", err)
	}
}

// Disputes survive a crash: replay reconstructs the disputed state,
// the disputing party, and the reason.
func TestNegotiationDisputeRestore(t *testing.T) {
	log := audit.New()
	c := NewCoordinator(log)
	privs, agents := registerFleet(t, c, 2)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); err != nil {
		t.Fatal(err)
	}
	if err := sa.Dispute("n1", "goods never shipped|paid anyway"); err != nil {
		t.Fatal(err)
	}

	c2 := NewCoordinator(audit.New())
	if err := c2.Restore(log); err != nil {
		t.Fatal(err)
	}
	if got := negStateOf(t, c2, "n1"); got != "disputed" {
		t.Fatalf("restored state = %q, want disputed", got)
	}
	for _, n := range c2.Status().Negotiations {
		if n.ID == "n1" {
			if n.DisputedBy != "spiffe://swarmnet/a0" || n.DisputeReason != "goods never shipped|paid anyway" {
				t.Fatalf("restored dispute = %+v", n)
			}
		}
	}
}

// Live negotiations (open or agreed) count against WithMaxOpenNegotiations;
// terminal states free their slot. Re-opening a live ID is rejected —
// reopening a terminal one starts fresh.
func TestMaxOpenNegotiations(t *testing.T) {
	c := NewCoordinator(audit.New(), WithMaxOpenNegotiations(2))
	privs, agents := registerFleet(t, c, 3)
	sa := c.Session("spiffe://swarmnet/a0")
	sb := c.Session("spiffe://swarmnet/a1")

	if err := sa.OpenNegotiation("n1", agents[1], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n2", agents[2], "bid"); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n3", agents[1], "bid"); !errors.Is(err, ErrThrottle) {
		t.Fatalf("third open: %v, want ErrThrottle", err)
	}
	// Re-opening a live negotiation is rejected — a live session's state
	// can't be silently reset.
	if err := sa.OpenNegotiation("n1", agents[2], "bid"); err == nil {
		t.Fatal("re-open of live negotiation should fail")
	}
	// Declining frees a slot.
	if err := c.decline("spiffe://swarmnet/a0", "n2"); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n3", agents[1], "bid"); err != nil {
		t.Fatalf("open after decline: %v", err)
	}
	// Agreed still counts as live: settle n1 to free the slot.
	if err := sa.Offer(offerFor(t, "n1", agents[0], 0, 100, privs[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.Accept("n1"); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n4", agents[2], "bid"); !errors.Is(err, ErrThrottle) {
		t.Fatalf("open while n1 agreed: %v, want ErrThrottle", err)
	}
	if err := sa.Settle("n1", nil); err != nil {
		t.Fatal(err)
	}
	if err := sb.Settle("n1", nil); err != nil {
		t.Fatal(err)
	}
	if err := sa.OpenNegotiation("n4", agents[2], "bid"); err != nil {
		t.Fatalf("open after settle: %v", err)
	}
	// Re-opening the settled negotiation starts fresh (doesn't need a slot
	// for the replaced terminal record, but the cap counts n3+n4 live → 2).
	if err := sa.OpenNegotiation("n1", agents[1], "bid"); !errors.Is(err, ErrThrottle) {
		t.Fatalf("re-open terminal at cap: %v, want ErrThrottle", err)
	}
}

func negStateOf(t *testing.T, c *Coordinator, id string) string {
	t.Helper()
	st := c.Status()
	for _, n := range st.Negotiations {
		if n.ID == id {
			return n.State
		}
	}
	t.Fatalf("negotiation %s not in status", id)
	return ""
}

func settledBy(t *testing.T, c *Coordinator, id string) []string {
	t.Helper()
	st := c.Status()
	for _, n := range st.Negotiations {
		if n.ID == id {
			return n.SettledBy
		}
	}
	t.Fatalf("negotiation %s not in status", id)
	return nil
}

func attestationsOf(t *testing.T, c *Coordinator, id string) []a2a.Attestation {
	t.Helper()
	for _, n := range c.Status().Negotiations {
		if n.ID == id {
			return n.Attestations
		}
	}
	t.Fatalf("negotiation %s not in status", id)
	return nil
}

func cardOf(t *testing.T, c *Coordinator, agentID string) *a2a.CapabilityCard {
	t.Helper()
	card, ok := c.cards[agentID]
	if !ok {
		t.Fatalf("agent %s not registered", agentID)
	}
	return &card
}
