<p align="center">
  <img src="docs/assets/mark.svg" alt="swarmnet" width="72">
</p>

# SwarmNet: Open-Core A2A Multi-Agent Auction & Consensus Protocol

> Sealed bids. Signed agreements. A ledger that outlives the deal.

[![CI](https://github.com/creova-gif/swarmnet/actions/workflows/ci.yml/badge.svg)](https://github.com/creova-gif/swarmnet/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0%2FMIT-blue)](LICENSE)
[![Go](https://img.shields.io/badge/go-%E2%89%A51.23-00ADD8)](go.mod)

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
# -audit persists the audit log (replayed + restored at boot, fsynced per event)
# -ops serves /healthz + /status; -console serves the live dashboard
go run ./cmd/swarmnetd -addr 127.0.0.1:8443 -ca-key-out ca-key.pem \
  -audit audit.jsonl -ops 127.0.0.1:9091 -console 127.0.0.1:9090

# An agent process over the wire (separate terminal)
go run ./cmd/agent -ca-cert ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/agent-0 -agent agent-0 -key a0.key -op register
go run ./cmd/agent -ca-cert ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/agent-0 -agent agent-0 -key a0.key \
  -op bid -auction task-1 -price 10

# Replay + verify a persisted audit log
go run ./cmd/swarmnet audit replay audit.jsonl
```

The console at `http://127.0.0.1:9090` shows agents, auctions, reputations,
and the audit tail live (auto-refresh, read-only — bind it to localhost).

### Auto-federation

Two daemons on a shared dev CA relay bids and sync reputation automatically:

```sh
# terminal 1: mint a shared CA
go run ./cmd/swarmnetd -addr :8443 -ca-key-out ca-key.pem \
  -spiffe spiffe://swarmnet/coordinator-a \
  -peers spiffe://swarmnet/coordinator-b@127.0.0.1:8444

# terminal 2: load the same CA, federate back
go run ./cmd/swarmnetd -addr :8444 -ca ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/coordinator-b \
  -peers spiffe://swarmnet/coordinator-a@127.0.0.1:8443
```

Every `-peer-interval` (default 30s) each daemon relays its open-auction
bids, pushes a signed reputation snapshot (identity bound to the peer's
mTLS SPIFFE ID, merge-min'd), and asks the peer for its own targets —
gossiping newly discovered coordinators into its outbound dial set, with
the dialed SVID pinned to the expected peer SPIFFE. Discovered peers are
outbound targets only: inbound relay/query authorization stays
operator-controlled via `-peers` plus `-accept-peers` (inbound-only; `-neg-ttl`/`-auction-ttl` bound silent negotiations and abandoned auctions
SPIFFE IDs that are never dialed). One seed edge is enough to learn the
whole mesh; ADR 0005 covers the trust model.

### Live LLM baseline

```sh
OPENAI_API_KEY=... go run ./benchmarks -baseline live
# optional: SWARMNET_LLM_BASE / SWARMNET_LLM_MODEL for compatible endpoints
```

Writes `latest-laboratory.json` — the live-API result is tagged
`laboratory`, never `production`.

Agents connect over mutual TLS presenting a SPIFFE SVID; every protocol
operation is bound to the transport-authenticated identity. For
production, pass `-spire-socket` to `swarmnetd`/`agent` to source SVIDs
from a SPIRE agent's workload API — rotation applies per handshake, and
the workload's SPIFFE ID comes from the issued SVID (ADR 0012).
`scripts/spire-smoke/run.sh` verifies this path live against real
spire-server/agent containers (docker required).

See `docs/THREAT_MODEL.md` for the security model, `docs/api/WIRE.md` for the
op reference, `docs/architecture/OVERVIEW.md` for system boundaries,
`docs/deployment/OPERATIONS.md` for running `swarmnetd` (flags, SPIRE,
federation, resource caps), and `docs/adr/` for design decisions.

## Negotiation

Beyond single-shot auctions, two or more registered agents can
negotiate directly — signed offers and counter-offers rotating
round-robin through the coordinator until every party accepts or one
walks away (ADR 0007, ADR 0016):

```sh
# agent-0 opens a negotiation with agent-1 over the "bid" capability
go run ./cmd/agent -ca-cert ca.pem -ca-key ca-key.pem \
  -spiffe spiffe://swarmnet/agent-0 -agent agent-0 -key a0.key \
  -op neg-open -neg deal-1 -counter agent-1 -capability bid

# agent-0 offers at round 0, agent-1 counters at round 1
go run ./cmd/agent ... -op neg-offer -neg deal-1 -round 0 -price 100
go run ./cmd/agent ... -op neg-offer -neg deal-1 -round 1 -price 85

# agent-0 accepts the standing offer → signed Agreement
go run ./cmd/agent ... -op neg-accept -neg deal-1

# after delivery: each party attests execution → deal settles
go run ./cmd/agent ... -op neg-settle -neg deal-1   # from agent-0 (signs with -key)
go run ./cmd/agent ... -op neg-settle -neg deal-1   # from agent-1 (signs with -key)

# or if execution went wrong: either party formally contests the deal
go run ./cmd/agent ... -op neg-dispute -neg deal-1 -reason "delivered late"
```

The coordinator enforces round-robin turn order and verifies every
offer signature (forged offers decay reputation); `WithMaxNegRounds`
bounds non-converging sessions and `WithNegTTL` / `neg-open -ttl`
bounds silent ones — the deadline is log-recorded so replay expires
identically. Every transition is audit-logged and survives crash
recovery; `status` shows parties, rounds, deadlines, agreements,
attestations, and dispute records.

`neg-mopen` opens a session with 2+ counterparties (`-parties
agent-1,agent-2` — agent IDs or bare `spiffe://` pending slots):
offers rotate round-robin, `neg-accept` collects consent, and the
agreement forms only when every party accepts — a counter-offer
resets acceptances (ADR 0016). Once agreed, `neg-fulfill` anchors a
signed deliverable record — the deliverable's SHA-256 digest plus an
optional locator — onto the deal, and keeps accepting evidence on
`settled` and `disputed` states: the ledger links the deal to actual
work, verifiable offline against the fulfilling party's card
(ADR 0017). And `neg-chain` turns the deal back into a market: any
party can open an execution auction bound to the agreement — it
inherits the capability and enforces the negotiated price as a
reserve ceiling, so competitive fulfillment can't clear above the
deal's terms (ADR 0018).

Negotiation also reaches across trust domains: `neg-open` accepts a
bare `spiffe://` counterparty (a pending responder that binds on its
first offer), and an authorized peer coordinator can relay the
responder's card + signed offers in via `neg-relay`. With `neg-out`
and `neg-pull`, a cross-org agent negotiates entirely through its home
coordinator — it lodges signed offers for forwarding and reads remote
negotiation state back, party-gated — never dialing the host (ADR 0008).

## Federation

Coordinators in different SPIFFE trust domains federate two ways:

- **Reputation sharing** — signed snapshots propagate merge-min, so a bad
  actor's low reputation follows it across orgs but cannot be laundered
  upward (`Coordinator.ExportReputation`/`ImportReputation`).
- **Bid relay** — an authorized peer coordinator pushes its local bids into
  a remote auction. The host re-verifies the card signature, bid signature,
  and commitment binding for every relayed entry, so a peer can censor but
  never forge (ADR 0004):

```go
coord := auction.NewCoordinator(log,
    auction.WithFederatedPeers("spiffe://org-b/coord-b"))
// ... serve via transport.NewServer; the peer pushes with client.Relay(entry)
// or relays a whole auction with federation.RelayAuction(client, coord, id)
```

## Layout

- `pkg/a2a` — signed CapabilityCard / TaskBid / Offer / Agreement / ConsensusResult schemas
- `pkg/auction` — commit–reveal Vickrey coordinator, bilateral negotiation, sessions, throttling, reputation, status/restore
- `pkg/consensus` — Byzantine quorum verifier with equivocation evidence
- `pkg/audit` — hash-chained append-only log with JSONL persistence
- `pkg/transport` — mTLS SVID attestation + NDJSON wire server/client
- `pkg/federation` — cross-coordinator bid relay + reputation snapshots
- `pkg/console` — embedded live dashboard (`/api/status`, `/api/audit`)
- `pkg/llm` — OpenAI-compatible client for the live benchmark baseline
- `benchmarks/` — seeded harness, tier-tagged results
- `evals/fixtures/` — versioned edge-case fixtures with provenance

## Verification

```sh
go vet ./... && go test -race ./...
```
