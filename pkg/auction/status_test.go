package auction

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/audit"
)

// TestStatusRestore simulates a daemon crash + restart: a coordinator runs a
// full auction, the audit log is persisted and reloaded, a fresh coordinator
// restores from it, and its Status must reflect the pre-crash state.
func TestStatusRestore(t *testing.T) {
	var buf bytes.Buffer
	l := audit.New()
	l.Sink(&buf)
	c := NewCoordinator(l)

	privs, agents := registerFleet(t, c, 4)
	if err := c.Open("t1", "bid"); err != nil {
		t.Fatal(err)
	}
	for i, priv := range privs {
		bid := bidFor(t, "t1", agents[i], float64(10+i), priv)
		if err := c.Commit("t1", bid.AgentID, bid.Commitment()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reveal(bid); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.Close("t1")
	if err != nil {
		t.Fatal(err)
	}
	before := c.Status()

	loaded, err := audit.Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	c2 := NewCoordinator(loaded)
	if err := c2.Restore(loaded); err != nil {
		t.Fatal(err)
	}
	after := c2.Status()

	if len(after.Agents) != len(before.Agents) {
		t.Fatalf("agents: got %d want %d", len(after.Agents), len(before.Agents))
	}
	if len(after.Auctions) != 1 {
		t.Fatalf("auctions: got %d want 1", len(after.Auctions))
	}
	a := after.Auctions[0]
	if !a.Closed || a.Commits != 4 || a.Reveals != 4 {
		t.Fatalf("auction state: %+v", a)
	}
	if a.Result == nil || a.Result.WinnerID != res.WinnerID ||
		a.Result.ClearingPrice != res.ClearingPrice || a.Result.TotalBids != res.TotalBids {
		t.Fatalf("result: %+v want %+v", a.Result, res)
	}
	// SPIFFE index rebuilt: the restored coordinator must resolve identities.
	if got := c2.spiffes["spiffe://swarmnet/a2"]; got != "a2" {
		t.Fatalf("spiffe resolution: %q", got)
	}
}

// TestStatus reports live auction progress mid-flight.
func TestStatus(t *testing.T) {
	c, privs := setup(t, 2)
	if err := c.Open("x", "bid"); err != nil {
		t.Fatal(err)
	}
	bid := bidFor(t, "x", "a0", 5, privs[0])
	if err := c.Commit("x", bid.AgentID, bid.Commitment()); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Agents) != 2 || len(st.Auctions) != 1 {
		t.Fatalf("status: %+v", st)
	}
	a := st.Auctions[0]
	if a.ID != "x" || a.Commits != 1 || a.Reveals != 0 || a.Closed {
		t.Fatalf("auction: %+v", a)
	}
	if st.Events != c.Log.Len() {
		t.Fatalf("events: %d vs %d", st.Events, c.Log.Len())
	}
	for _, ag := range st.Agents {
		if ag.Reputation <= 0 || ag.SPIFFEID != fmt.Sprintf("spiffe://swarmnet/%s", ag.AgentID) {
			t.Fatalf("agent: %+v", ag)
		}
	}
}
