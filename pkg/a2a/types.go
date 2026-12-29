package a2a

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
)

// ValidSPIFFE reports whether id is a well-formed spiffe://trust-domain/path
// workload identifier. Transport-level mTLS pinning is documented as queued
// work in docs/THREAT_MODEL.md.
func ValidSPIFFE(id string) bool {
	rest, ok := strings.CutPrefix(id, "spiffe://")
	if !ok {
		return false
	}
	domain, path, ok := strings.Cut(rest, "/")
	return ok && domain != "" && path != ""
}

// CapabilityCard is an agent's signed advertisement of what it can do.
type CapabilityCard struct {
	AgentID      string
	SPIFFEID     string
	Capabilities []string
	CostPerTask  float64
	AvgLatencyMs float64
	Reliability  float64
	PublicKey    ed25519.PublicKey
	Signature    []byte
}

func (c *CapabilityCard) Canonical() []byte {
	b := append([]byte(c.AgentID), '|')
	b = append(b, c.SPIFFEID...)
	var f [24]byte
	binary.LittleEndian.PutUint64(f[0:8], math.Float64bits(c.CostPerTask))
	binary.LittleEndian.PutUint64(f[8:16], math.Float64bits(c.AvgLatencyMs))
	binary.LittleEndian.PutUint64(f[16:24], math.Float64bits(c.Reliability))
	b = append(b, f[:]...)
	for _, cap := range c.Capabilities {
		b = append(b, cap...)
		b = append(b, ',')
	}
	return b
}

func (c *CapabilityCard) Sign(priv ed25519.PrivateKey) {
	c.PublicKey = priv.Public().(ed25519.PublicKey)
	c.Signature = ed25519.Sign(priv, c.Canonical())
}

func (c *CapabilityCard) Verify() bool {
	return len(c.PublicKey) == ed25519.PublicKeySize &&
		ed25519.Verify(c.PublicKey, c.Canonical(), c.Signature)
}

// TaskBid is a sealed-bid offer: the commitment is published first, then the
// full bid is revealed and must hash back to the commitment.
type TaskBid struct {
	AuctionID string
	AgentID   string
	Price     float64
	ETAMs     float64
	Nonce     [16]byte
	Signature []byte
}

func (b *TaskBid) Payload() []byte {
	p := append([]byte(b.AuctionID), '|')
	p = append(p, b.AgentID...)
	var f [16]byte
	binary.LittleEndian.PutUint64(f[0:8], math.Float64bits(b.Price))
	binary.LittleEndian.PutUint64(f[8:16], math.Float64bits(b.ETAMs))
	p = append(p, f[:]...)
	return append(p, b.Nonce[:]...)
}

func (b *TaskBid) Commitment() [32]byte { return sha256.Sum256(b.Payload()) }

func (b *TaskBid) Sign(priv ed25519.PrivateKey) {
	b.Signature = ed25519.Sign(priv, b.Payload())
}

func (b *TaskBid) Verify(card *CapabilityCard) bool {
	return len(card.PublicKey) == ed25519.PublicKeySize &&
		ed25519.Verify(card.PublicKey, b.Payload(), b.Signature)
}

// Offer is one signed proposal in a bilateral negotiation. Rounds are
// assigned by the coordinator and covered by the signature, so a replayed
// or renumbered offer fails verification or turn checks.
type Offer struct {
	NegotiationID string
	Round         int
	AgentID       string
	Price         float64
	Terms         string
	Signature     []byte
}

func (o *Offer) Payload() []byte {
	p := append([]byte(o.NegotiationID), '|')
	p = append(p, byte(o.Round>>8), byte(o.Round))
	p = append(p, '|')
	p = append(p, o.AgentID...)
	var f [8]byte
	binary.LittleEndian.PutUint64(f[0:8], math.Float64bits(o.Price))
	p = append(p, f[:]...)
	p = append(p, '|')
	p = append(p, o.Terms...)
	return p
}

func (o *Offer) Sign(priv ed25519.PrivateKey) {
	o.Signature = ed25519.Sign(priv, o.Payload())
}

func (o *Offer) Verify(card *CapabilityCard) bool {
	return len(card.PublicKey) == ed25519.PublicKeySize &&
		ed25519.Verify(card.PublicKey, o.Payload(), o.Signature)
}

// Attestation is a signed execution claim for an agreed negotiation —
// the portable counterpart of the session-bound neg-settle op. A third
// party can verify it offline against the attesting party's capability
// card: the signature covers the negotiation ID and the attesting
// SPIFFE identity.
type Attestation struct {
	NegotiationID string
	Peer          string // attesting party's SPIFFE ID
	Signature     []byte
}

// Payload is the canonical signing payload: negID|peer.
func (a *Attestation) Payload() []byte {
	return append(append([]byte(a.NegotiationID), '|'), a.Peer...)
}

// Sign produces the ed25519 attestation signature.
func (a *Attestation) Sign(priv ed25519.PrivateKey) {
	a.Signature = ed25519.Sign(priv, a.Payload())
}

// Verify checks the signature against the attesting party's card.
func (a *Attestation) Verify(card *CapabilityCard) bool {
	return len(card.PublicKey) == ed25519.PublicKeySize &&
		ed25519.Verify(card.PublicKey, a.Payload(), a.Signature)
}

// Agreement is the terminal outcome of an accepted negotiation — the
// standing offer, the parties, and how many rounds it took. Parties
// lists every bound agent ID (initiator first); InitiatorID/ResponderID
// are kept populated for bilateral sessions.
type Agreement struct {
	NegotiationID string
	InitiatorID   string
	ResponderID   string
	Parties       []string
	Capability    string
	Price         float64
	Terms         string
	Rounds        int
}

// Fulfillment is a signed record anchoring a negotiation to delivered
// work — the fulfillment bridge. A third party verifies it offline
// against the fulfilling party's card: the signature covers the
// negotiation, the attesting SPIFFE identity, the deliverable digest,
// and the optional locator.
type Fulfillment struct {
	NegotiationID string
	Peer          string
	Hash          [32]byte
	URI           string
	Signature     []byte
}

// Payload is the canonical signing payload: negID|peer|hash|uri.
func (f *Fulfillment) Payload() []byte {
	p := append(append([]byte(f.NegotiationID), '|'), f.Peer...)
	p = append(p, '|')
	p = append(p, f.Hash[:]...)
	p = append(p, '|')
	return append(p, f.URI...)
}

func (f *Fulfillment) Sign(priv ed25519.PrivateKey) {
	f.Signature = ed25519.Sign(priv, f.Payload())
}

// Verify checks the signature against the fulfilling party's card.
func (f *Fulfillment) Verify(card *CapabilityCard) bool {
	return len(card.PublicKey) == ed25519.PublicKeySize &&
		ed25519.Verify(card.PublicKey, f.Payload(), f.Signature)
}

// ConsensusResult is the auction outcome the quorum votes on.
type ConsensusResult struct {
	AuctionID     string
	WinnerID      string
	ClearingPrice float64
	TotalBids     int
}
