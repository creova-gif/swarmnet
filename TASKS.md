# swarmnet — Execution Checklist

## Day 1–5 Quickstart — done 2026-12-12 (synthetic tier)

- [x] Define typed A2A CapabilityCard, TaskBid, and ConsensusResult schemas — `pkg/a2a`, ed25519-signed
- [x] Implement Contract-Net sealed-bid auction coordinator + Byzantine-resilient quorum verifier — `pkg/auction` (commit–reveal Vickrey), `pkg/consensus` (n−f quorum, equivocation detection)
- [x] Run 20-agent simulation with 30% deliberately faulty agents verifying >= 90% accuracy retention — `pkg/sim`: 100% correct awards, quorum reached on all 10 tasks
- [x] Measure auction dispatch overhead (< 15ms) and cost savings vs. static routing — 1.7ms/auction dispatch; 61.5% cost savings vs. static round-robin (`benchmarks/results/latest-synthetic.json`)

## Hardening & baselines — done 2026-12-12

- [x] Auction lifecycle: `Open`/close gates, capability matching, dedup commits/reveals, deterministic AgentID tie-break — `pkg/auction`
- [x] SPIFFE ID format validation + uniqueness at registration (transport pinning still queued) — `pkg/a2a.ValidSPIFFE`
- [x] Generic LLM-wrapper baseline in `benchmarks/` (modeled ungrounded estimates): 23.9% cost savings vs. LLM baseline, 100% vs 40% award accuracy
- [x] `evals/`: versioned edge-case fixtures with provenance manifest — `evals/fixtures/v1` (4 fixtures, replayed by `evals_test.go`)
- [x] Volume throttling: per-auction bidder cap + concurrent-open-auction cap — `pkg/auction` options, `TestThrottleLimits`
- [x] CI gates: `TestCoreWithoutEE` step (build+test with `ee/` removed) + secret-redaction grep scan + demo smoke test

## Next — M2 → M3 (Verified Advantage)

- [ ] Live baseline data: run benchmark against a real LLM-wrapper implementation (current baseline is a statistical model) and/or pilot-tier data
- [x] Transport-identity binding: `BoundSession` enforces peer-SPIFFE == claimed identity — `pkg/auction/session.go`, `TestBoundSessionIdentity`
- [x] mTLS SVID attestation: `pkg/transport` extracts peer SPIFFE ID from verified client cert URI SAN over TLS 1.3 — `TestMTLSSessionBinding`, `TestNoSVIDRejected`
- [x] Network transport: `transport.Server` serves register/open/commit/reveal/close as NDJSON over mTLS TCP — `TestAuctionOverMTLS` (cross-identity reveal rejected on the wire)
- [x] `cmd/swarmnetd`: coordinator daemon with dev-CA bootstrap — `transport.DevCA`/`Issue`, smoke-tested (mTLS LISTEN + ca.pem emitted)
- [x] `transport.Client` + `cmd/agent`: agent binary self-issues dev SVID, persists signing key, runs register/open/bid/settle over mTLS — verified end-to-end between separate OS processes
- [ ] SPIRE/go-spiffe workload API integration for production SVID issuance + rotation (docs/THREAT_MODEL.md TB1/TB2)
- [x] Per-identity rate limiting: sliding-window op cap per agent — `WithRateLimit`, `TestPerIdentityRateLimit`
- [x] Reputation decay: violation penalties decay trust, scale the rate limit, floor rejects chronic offenders — `WithReputation`, `TestReputationDecay`
- [x] Reputation recovery: clean ops restore trust, capped at 1 — `WithReputationRecovery`, `TestReputationRecovery`
- [x] Tenant isolation: `WithTrustDomain` pins registration to a SPIFFE trust domain — `TestTenantIsolation`
- [x] Cross-coordinator reputation sharing: signed `federation.Snapshot` + merge-min — `TestReputationSnapshotSharing`
- [x] Federated cross-org bidding via authorized peer relay (ADR 0004; reputation syncs separately)
