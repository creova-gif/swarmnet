# Contributing

## Development setup

Go 1.23+, near-zero dependencies — the core is stdlib-only except
`pkg/transport/spire.go`, which uses `go-spiffe/v2` for SPIRE-issued
SVIDs (ADR 0012). Any new dependency needs an ADR before the PR:

```sh
go vet ./... && go test -race ./...
```

## Before you edit

Read `AGENTS.md` first — it carries the repo's non-negotiable invariants:

- **Open-core boundary:** core features live outside `ee/` (Apache-2.0/MIT);
  enterprise governance lives inside `ee/` under its own license. Core
  tests must pass with `ee/` deleted — CI enforces this.
- **Honest verification:** never claim latency, accuracy, or safety numbers
  without a seeded, tier-tagged benchmark in `benchmarks/`.
- **Design choices** get an ADR in `docs/adr/`; **threat-model changes** get
  a mitigation row + a real test gate in `docs/THREAT_MODEL.md`.
- **Moat register:** update `docs/strategy/moat_register.yaml` when
  capabilities, benchmarks, or maturity gates advance — never inflate
  `M0–M6` gates without reproducible evidence.

## Conventions

- Wire ops are newline-delimited JSON in `pkg/transport`; every operation is
  bound to the mTLS-authenticated SPIFFE identity via `BoundSession`.
- Edge cases belong in `evals/fixtures/` (versioned, with provenance in the
  manifest) — write the fixture, then fix the code it exposes.
- `gofmt` clean; comments explain *why*, not what.

## Pull requests

PRs use the template in `.github/PULL_REQUEST_TEMPLATE.md` — fill in the
moat checklist and verification evidence sections. CI gates: vet + `-race`
tests, fuzz smoke on the decode path, demo smoke, `ee/`-removal build/test,
and a secret-hygiene scan.

## Security

Report vulnerabilities per `SECURITY.md` — do not open public issues for
exploitable findings.
