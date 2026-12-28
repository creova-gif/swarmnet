# PRODUCT_ARCHITECTURE — swarmnet

Condensed from `docs/architecture/OVERVIEW.md` + 15 ADRs. See those for
decision rationale (problem / alternatives / choice / implications).

## Domain model
- **CapabilityCard** — agent identity manifest (SPIFFE + capabilities +
  ed25519 key); the signature root for offers/agreements/attestations.
- **Auction** — sealed-bid Vickrey: commit (`H(bid‖nonce)`) → reveal →
  Byzantine-quorum result.
- **Negotiation** — bilateral signed-offer state machine; `Agreement`
  on accept; `Attestation`s on settle; dispute preserves evidence.
- **PeerSet** — coordinator-level federation ACL (SPIFFE-based).
- **Audit log** — append-only hash-chained event log; `Restore`
  replays it as source of truth.

## Boundaries
- ops plane: NDJSON-over-mTLS listener (agents + peer coordinators)
- console plane: optional read-only HTTP (no auth — loopback)
- federation plane: same mTLS listener, peer-gated ops
- audit plane: file append + replay
- `ee/` enterprise boundary: separate license, core can't import (CI-enforced)

## API contracts & versioning
Wire ops are the contract (docs/api/WIRE.md); evals v2 fixtures are the
conformance suite. Semver releases (v0.8.0); `pipe` audit payloads are
canonical strings — hex-encoding rule for free text preserves replay.

## AuthN/AuthZ
mTLS + SPIFFE identity everywhere (dev CA or SPIRE). Party-gating on
negotiation ops; opener-gating on cancel; admin-gating on peer ACL.
No user model/multi-tenancy — agents are the tenants.

## Observability
`status` op snapshot + audit hash chain + console. No metrics exporter
(by design: protocol substrate, not SaaS).

## Fault tolerance
Byzantine quorum settlement; TTL expiry; courier retries on neg-pull;
deterministic replay recovery. Terminal records are durable.

## Deliberate non-goals
Execution/transfer machinery (ADR 0013), arbitration/resolution
(ADR 0015), tokens/chains (counter-positioning), persistence engine
beyond the audit log.
