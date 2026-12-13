# ADR 0004 — Federated bid relay with cryptographic re-verification

## Status

Accepted

## Context

Cross-organization auctions need agents in one SPIFFE trust domain to bid
into auctions hosted by a coordinator in another. Two designs:

- **Direct registration**: the remote agent holds an SVID the host CA trusts
  and registers/commits/reveals itself. Works only when the host trusts the
  foreign CA — not always true.
- **Coordinator relay**: the agent's home coordinator exports its local
  commit+reveal pairs and pushes them to the host over an authenticated
  coordinator-to-coordinator mTLS channel.

## Decision

Implement the relay (`BoundSession.Relay`, `Coordinator.Export`, transport
`relay` op, `federation.RelayAuction`). The host re-verifies every relayed
entry independently:

- capability-card signature (agent key possession)
- bid signature against that card
- commitment binds to the revealed payload
- card SPIFFE domain equals the relaying peer's domain — a peer in
  `spiffe://D` may only relay `spiffe://D/*` agents and cannot inject
  identities from other organizations
- authorized-peer allowlist (`WithFederatedPeers`), auction lifecycle, and
  the per-auction bid cap all still apply

## Consequences

The peer's trust is limited to **liveness**: it may censor or delay its own
agents' bids but cannot forge, alter, or replay them (dedup on
auction+agent). Commit-phase hiding exists only within the home
coordinator — commitment and reveal arrive together at the host, so a
malicious relay could in principle front-run its own agents' bids at the
host; the commitment hash still prevents post-hoc alteration.

## Alternatives rejected

- Blind trust in relayed payloads — a compromised peer could fabricate bids.
- Full distributed commit–reveal across coordinators — adds ordering and
  liveness complexity with no additional forgery resistance over the relay.
