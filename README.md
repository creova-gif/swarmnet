# SwarmNet: Open-Core A2A Multi-Agent Auction & Consensus Protocol

- **Spec Doc:** [SwarmNet: Open-Core A2A Multi-Agent Auction & Consensus Protocol](https://docs.google.com/document/d/11MR0X3KZh7Kog4Wi81cWNHHcgxNgHkQzAeEfN2iIMAE/edit?usp=drivesdk&ouid=110227624285917376281)
- **Roadmap:** [00 - Sorvex Labs](https://docs.google.com/document/d/1mg1C239N5HJAvd8HAl2oJxnJRkkxJv0Fdq8p9hslbyA/edit?usp=drivesdk&ouid=110227624285917376281)
- **License:** Open-Core (Apache-2.0/MIT outside `ee/`; commercial `ee/LICENSE` inside `ee/`).

## Quickstart

Requires Go 1.23+.

```sh
# In-process demo: 20-agent sealed-bid auction, 6 Byzantine, quorum vote
go run ./cmd/swarmnet -agents 20 -faulty 6 -seed 42

# Reproducible benchmark vs static + LLM-wrapper baselines
go run ./benchmarks

# Coordinator daemon over mTLS (dev CA + key written to ca.pem/ca-key.pem)
go run ./cmd/swarmnetd -addr 127.0.0.1:8443 -ca-key-out ca-key.pem

# An agent process over the wire (separate terminal)
go run ./cmd/agent -ca-cert ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/agent-0 -agent agent-0 -key a0.key -op register
go run ./cmd/agent -ca-cert ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/agent-0 -agent agent-0 -key a0.key \
  -op bid -auction task-1 -price 10
```

Agents connect over mutual TLS presenting a SPIFFE SVID; every protocol
operation is bound to the transport-authenticated identity. See
`docs/THREAT_MODEL.md` for the security model and `docs/adr/` for design
decisions.

## Layout

- `pkg/a2a` — signed CapabilityCard / TaskBid / ConsensusResult schemas
- `pkg/auction` — commit–reveal Vickrey coordinator, sessions, throttling, reputation
- `pkg/consensus` — Byzantine quorum verifier with equivocation evidence
- `pkg/audit` — hash-chained append-only log
- `pkg/transport` — mTLS SVID attestation + NDJSON wire server
- `benchmarks/` — seeded harness, tier-tagged results
- `evals/fixtures/` — versioned edge-case fixtures with provenance

## Verification

```sh
go vet ./... && go test -race ./...
```
