# PRODUCT.md — swarmnet

## What it is
swarmnet is an open-core agent-to-agent (A2A) auction and consensus
protocol in Go. Autonomous agents register capability cards, bid in
sealed-bid Vickrey auctions, negotiate bilaterally with signed offers,
and settle execution with dual attestations — all over mTLS with
SPIFFE identities and an append-only audit log. Coordinators federate
across trust domains via offer relay, reputation snapshots, and peer
gossip. `ee/` holds enterprise governance; core is MIT/Apache-2.0.

## Who uses it
- Platform engineers running `swarmnetd` coordinators (dev CA or SPIRE)
- Agent developers driving `agent` CLI / `pkg/transport` Client over
  NDJSON wire ops
- Operators watching the embedded console (agents, auctions,
  negotiations, reputation, peers, audit feed)

## Differentiation (moats, see docs/strategy/moat_register.yaml)
- Process power: auction outperforms live LLM routing by 53.6% cost
  (verified M3, benchmarks/)
- Switching costs: audit-anchored identity + reputation ledger
- Counter-positioning: no token, no chain — SPIFFE native

## Surfaces
- `swarmnetd` — coordinator daemon (ops/console HTTP)
- `agent` — CLI for every wire op
- `cmd/swarmnet` — self-contained demo/audit replay
- `pkg/console/index.html` — embedded ops dashboard (Operate mode:
  dense, monospace, dark, scan-first)
- `benchmarks/` — seeded reproducible benchmark vs LLM baseline
- `evals/` — fixture-driven protocol conformance tests

## Non-negotiables (AGENTS.md/CLAUDE.md)
- Core works standalone with `ee/` deleted (CI-enforced)
- Never inflate moat maturity without reproducible evidence
- Design choices recorded in docs/adr/
- `go vet` + `go test -race` must pass; fuzz decode path in CI
