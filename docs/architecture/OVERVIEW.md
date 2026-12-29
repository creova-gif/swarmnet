# Architecture Overview

## System boundaries

swarmnet is a **coordinator-centric protocol library + daemon**, not a
platform. Trust domain = one coordinator (`swarmnetd`) + its registered
agents. Coordinators federate peer-to-peer across domains; there is no
global state, no chain, no token.

```
 agents (agent CLI / transport.Client)
   │ NDJSON ops over mTLS
   ▼
 swarmnetd ── ops listener (:9462) ──► pkg/auction.Coordinator
   │                                    (state machine + caps)
   ├─ console :port (opt) ──► pkg/console (read-only HTML + /api/*)
   └─ audit file (-audit) ◄── append-only hash-chained event log
   ▲ mTLS, peer-authorized ops (relay/rep/peers/neg-relay)
 peer coordinators (other trust domains)
```

## Packages

| pkg | owns |
|---|---|
| `a2a` | wire types (TaskBid, CapabilityCard, Offer, Agreement, Attestation) + commit/verify crypto |
| `auction` | Coordinator state machine: auctions, negotiations, reputation, caps, TTL, Restore replay |
| `transport` | NDJSON server + Client; mTLS handshake, SVID validation |
| `federation` | PeerSet ACL, reputation snapshot merge, gossip |
| `console` | embedded read-only dashboard |
| `sim` | seeded auction simulation (demo/benchmark substrate) |
| `ee/` | enterprise governance (separate license; core must not import) |

## Core invariants

- **Identities are SPIFFE SVIDs** — agents and coordinators present
  X.509-SVIDs; dev CA (`-ca-out`/`-ca`) or SPIRE socket (ADR 0012).
- **The audit log is the source of truth** — every mutation emits a
  pipe event; `Restore` deterministically replays it (signature
  re-verified). Caps are enforced on live ops, bypassed on replay.
- **Signatures bind to the registered card key** — offers, agreements,
  attestations verify against the signer's registered `CapabilityCard`.
- **Terminal state retention is deliberate** — `closed`/`results`/
  terminal negotiations persist as the durable ledger; *live* surfaces
  are capped (`-max-open`, `-max-neg`, `-max-agents`, `-max-bids`,
  `MaxPeerSet`, `-rate-ops`) and TTL'd (`-auction-ttl`, `-neg-ttl`).

## Lifecycle state machines

Auction: `open → (commits) → (reveals) → closed|cancelled|expired`
Negotiation: `open → agreed → settled|disputed`
              `open → declined|expired`
              `agreed|settled` → `neg-chain` → bound execution auction
              (capability inherited, agreed price = reveal reserve)

## Failure & recovery

Coordinator restart = reload audit log via `Restore`. Byzantine quorum
(ADR 0002) tolerates faulty reveal agents. Federation is
eventually-consistent gossip; `neg-out/neg-pull` is courier-assisted.

## Scale posture

Single-coordinator state is in-memory by design (protocol research
substrate). All unbounded surfaces are capped; no external DB. See
`docs/deployment/OPERATIONS.md` for the operator resource map.
