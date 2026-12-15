package federation

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func TestSnapshotHandler(t *testing.T) {
	coord := auction.NewCoordinator(audit.New())
	h := SnapshotHandler(coord)

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	snap := Snapshot{
		CoordinatorID: "spiffe://swarmnet/coordinator-b",
		TrustDomain:   "swarmnet",
		At:            time.Now(),
		Reputation:    map[string]float64{"rogue-agent": 0.1},
	}
	snap.Sign(priv)
	raw, err := EncodeSnapshot(snap, pub)
	if err != nil {
		t.Fatal(err)
	}

	// Right peer identity: admitted and merged.
	if err := h("spiffe://swarmnet/coordinator-b", raw); err != nil {
		t.Fatal(err)
	}

	// Identity spoof: snapshot claims coordinator-b but peer is mallory.
	if err := h("spiffe://swarmnet/mallory", raw); err == nil {
		t.Fatal("snapshot from wrong peer identity accepted")
	}

	// Tampered signature rejected.
	tampered := Snapshot{
		CoordinatorID: "spiffe://swarmnet/coordinator-b",
		TrustDomain:   "swarmnet",
		At:            time.Now(),
		Reputation:    map[string]float64{"rogue-agent": 99},
	}
	tampered.Sign(priv)
	bad, _ := EncodeSnapshot(tampered, pub)
	bad[len(bad)-30] ^= 1
	if err := h("spiffe://swarmnet/coordinator-b", bad); err == nil {
		t.Fatal("tampered snapshot accepted")
	}
}
