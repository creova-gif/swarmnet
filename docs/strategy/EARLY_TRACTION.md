# Early Traction Plan — swarmnet

No invented customers, testimonials, or metrics. This is a realistic
adoption path for an open-source protocol + reference implementation.

## Who it's for

1. **Primary:** engineers building multi-agent systems who need
   auditable task allocation without a bespoke consensus layer —
   platforms already on SPIFFE/SPIRE (Kubernetes-native shops,
   zero-trust infra teams).
2. **Secondary:** agent-economics researchers — the evals fixture corpus
   and seeded benchmarks are directly usable as a testbed.
3. **Commercial (ee/, future):** the same operators, when governance
   (policy, quotas, audit export) becomes a purchasing requirement.

## Wedge

The provable claim is the wedge: sealed-bid auctions beat live LLM
routing on cost by 53.6% (M3, reproducible via `benchmarks/`). Every
message leads with "run the benchmark yourself", not the number alone.

## Channels

- **GitHub/README** — the front door; already leads with the problem,
  quickstart, and verification path.
- **A2A/agent-infra communities** — SPIFFE/SPIRE ecosystem, agent
  framework Discords/forums; pitch = interop substrate, not a competing
  framework.
- **Content** — one deep write-up per ADR theme (negotiation lifecycle,
  attestation chain, federated trust). Technical depth over frequency.
- **Show, don't tell** — `cmd/swarmnet` demo + SPIRE smoke script are
  the demo assets; they run in minutes with zero signup.

## Onboarding path

README quickstart → dev-CA single coordinator → `agent` ops → console.
Time-to-first-auction target: under 10 minutes from clone. Friction to
watch: SPIRE setup (mitigate with dev-CA path prominence — already done).

## Pilot program

Offer to embed with 2–3 teams building agent marketplaces: they get
design input + direct support; we get real workload traces and the
first honest M4 signal. Candidates found through the A2A community
channels above.

## Measurement

Honest signals only: GitHub stars/clones, issue quality, external
contributor count, `spire-smoke` and benchmark reproductions reported
back, inbound pilot conversations. Activation metric: a user gets a
federated auction running between two trust domains.

## Conversion goals

M3→M4 for the primary moat = one real external deployment driving real
traffic. Nothing is claimed until it exists (AGENTS.md moat gates).
