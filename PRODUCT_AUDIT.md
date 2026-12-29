# PRODUCT_AUDIT — swarmnet (2026-12-28)

## Repository state
- Go module `github.com/creova-gif/swarmnet`, floor Go 1.23 (CI-pinned)
- Sole dep: `go-spiffe/v2 v2.5.0` (ADR 0012, pinned for 1.23 compat)
- Releases through v0.8.0; main = origin/main, no open PRs/issues
- License: core MIT/Apache-2.0; `ee/` separate (LICENSE + checker)

## Feature inventory (verified vs source + tests)
| Area | State | Evidence |
|---|---|---|
| Sealed-bid Vickrey auctions | Complete | ADR 0001, coordinator + tests |
| Byzantine quorum settlement | Complete | ADR 0002, consensus pkg |
| mTLS identity binding | Complete | ADR 0003, transport tests |
| Federation: bid relay, rep snapshots, peer gossip/discovery | Complete | ADR 0004–0006, mTLS tests |
| Bilateral negotiation lifecycle | Complete | ADR 0007: open→agreed→settled\|disputed; open→declined\|expired |
| Federated negotiation + courier (neg-out/neg-pull/neg-relay) | Complete | ADR 0008, live-verified |
| Cancel / TTL on auctions & negotiations | Complete | ADR 0009–0011 |
| SPIRE workload API SVIDs | Complete, live-verified | ADR 0012, scripts/spire-smoke |
| Settlement + signed attestations + dispute | Complete | ADR 0013–0015 |
| Resource caps (agents/auctions/negs/bids/peers/rate) | Complete | -max-* flags, tests |
| Evals fixture corpus | 23 v2 fixtures | evals/fixtures/v2 |
| Benchmarks vs LLM baseline | M3 verified | benchmarks/results/latest-laboratory.json |
| Console dashboard | Complete (single HTML, embedded) | pkg/console |

## Fake/placeholder scan
- Zero TODO/FIXME/MOCK/PLACEHOLDER in production code
- No hardcoded metrics: console renders live /status; all numbers flow
  from coordinator state
- Benchmark baseline can run mock (documented) or live LLM — both real

## Gaps found (see tracker for owners)
1. No `docs/architecture|deployment|api` — wire ops documented only
   via ADRs/README; no ops reference doc
2. No GitHub issue templates (PR template exists)
3. No `gofmt -l` gate in CI (vet covers semantics, not formatting)
4. Console: two-column grid with no responsive collapse below ~700px;
   audit feed has no row cap per section on very small screens
5. PRODUCT.md missing (created this session) — impeccable context anchor

## Update — brand & marketing landed
Paper kit authored (56 `--sn-*` tokens, 4 boards); DESIGN.md handoff;
`docs/assets/mark.svg` + `og.png` (1200×630); console reskinned to the
ink-board + seal system; `site/index.html` landing page built from the
designed hero — all claims honest (real ops, real benchmark figure).
