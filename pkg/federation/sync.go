package federation

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

// wireSnapshot is the on-the-wire form of a Snapshot: the signing public key
// travels with the payload because peers authenticate the *coordinator
// identity* via mTLS — the key only has to prove this snapshot was signed by
// the coordinator claiming it (CoordinatorID is bound to the session peer).
type wireSnapshot struct {
	Snapshot  Snapshot `json:"snapshot"`
	PublicKey []byte   `json:"public_key"`
}

// EncodeSnapshot serializes a signed snapshot for the "rep" wire op.
func EncodeSnapshot(s Snapshot, pub ed25519.PublicKey) ([]byte, error) {
	return json.Marshal(wireSnapshot{Snapshot: s, PublicKey: pub})
}

// SnapshotHandler returns a transport.Server.SnapshotHandler that admits a
// pushed snapshot only if its CoordinatorID equals the mTLS-authenticated
// peer identity and the signature verifies — then merge-mins the scores into
// dst. A peer can therefore only publish scores under its own identity, and
// merge-min semantics keep a lying peer's inflated scores harmless.
func SnapshotHandler(dst *auction.Coordinator) func(peer string, raw []byte) error {
	return func(peer string, raw []byte) error {
		var w wireSnapshot
		if err := json.Unmarshal(raw, &w); err != nil {
			return fmt.Errorf("federation: decode snapshot: %w", err)
		}
		if w.Snapshot.CoordinatorID != peer {
			return errors.New("federation: snapshot coordinator does not match peer identity")
		}
		if !w.Snapshot.Verify(ed25519.PublicKey(w.PublicKey)) {
			return errors.New("federation: bad snapshot signature")
		}
		dst.MergeReputation(w.Snapshot.Reputation)
		return nil
	}
}

// PushSnapshot signs and pushes the coordinator's current reputation table
// to one peer. coordinatorSPIFFE is this daemon's own identity; scores are
// read from coord.Status() so no internal accessor is needed.
func PushSnapshot(dst *transport.Client, coord *auction.Coordinator,
	coordinatorSPIFFE string, priv ed25519.PrivateKey) error {
	st := coord.Status()
	scores := make(map[string]float64, len(st.Agents))
	for _, a := range st.Agents {
		scores[a.AgentID] = a.Reputation
	}
	snap := Snapshot{
		CoordinatorID: coordinatorSPIFFE,
		TrustDomain:   trustDomain(coordinatorSPIFFE),
		At:            time.Now(),
		Reputation:    scores,
	}
	snap.Sign(priv)
	raw, err := EncodeSnapshot(snap, priv.Public().(ed25519.PublicKey))
	if err != nil {
		return err
	}
	return dst.PushReputation(raw)
}

// trustDomain extracts the domain from a SPIFFE ID (spiffe://domain/...).
func trustDomain(spiffeID string) string {
	const p = "spiffe://"
	rest := spiffeID
	if len(spiffeID) > len(p) && spiffeID[:len(p)] == p {
		rest = spiffeID[len(p):]
	}
	for i, r := range rest {
		if r == '/' {
			return rest[:i]
		}
	}
	return rest
}
