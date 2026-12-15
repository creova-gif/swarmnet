package main

import "testing"

// Determinism: same seed must produce identical cost figures.
// DispatchNsPerAuction is wall-clock and intentionally not compared.
func TestDeterministic(t *testing.T) {
	a, b := run(42, 20, 25, modelPicker(42), "model"), run(42, 20, 25, modelPicker(42), "model")
	if a.AuctionAvgCostPerTask != b.AuctionAvgCostPerTask ||
		a.StaticAvgCostPerTask != b.StaticAvgCostPerTask ||
		a.CostSavingsPct != b.CostSavingsPct ||
		a.AwardAccuracy != b.AwardAccuracy {
		t.Fatalf("nondeterministic result: %+v vs %+v", a, b)
	}
}

func TestAuctionBeatsStatic(t *testing.T) {
	r := run(42, 20, 25, modelPicker(42), "model")
	if r.CostSavingsPct <= 0 {
		t.Fatalf("auction routing shows no savings vs static: %.2f%%", r.CostSavingsPct)
	}
	if r.AwardAccuracy != 1.0 {
		t.Fatalf("award accuracy %.2f, want 1.0 with truthful agents", r.AwardAccuracy)
	}
}

func TestTierTag(t *testing.T) {
	if r := run(42, 5, 10, modelPicker(42), "model"); r.Tier != "synthetic" {
		t.Fatalf("tier = %q, want synthetic", r.Tier)
	}
}
