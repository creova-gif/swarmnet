# ADR 0006 — Admin-gated peer rotation and relay observability

## Status

Accepted

## Context

The federated-peer allowlist (`WithFederatedPeers`) was launch-time only:
rotating a compromised or decommissioned coordinator required restarting
`swarmnetd` with new flags, and there was no way to see how much traffic
each peer actually pushed. The threat model named this the remaining gap
in federated relay hardening — "production-grade peer rotation + relay
observability". Two designs:

- **Restart-only rotation**: keep the allowlist immutable after boot. Zero
  new attack surface, but a compromised peer stays authorized until every
  operator restarts — an availability and incident-response problem, not a
  security posture.
- **Runtime rotation through the audit log**: grant/revoke as ordinary
  coordinator operations, gated on the existing `WithAdmins` allowlist and
  appended to the audit log like every other state transition.

## Decision

Implement admin-gated rotation plus federation accounting:

- `Coordinator.GrantPeer` / `RevokePeer` mutate `relayPeers` and append
  `peer-grant` / `peer-revoke` events to the audit log. Both are
  idempotent; grants validate SPIFFE syntax.
- `BoundSession.GrantPeer` / `RevokePeer` restrict the ops to sessions
  bound to an identity in `WithAdmins` — the same allowlist that already
  gates cross-operator open/close (`ErrNotAdmin` otherwise).
- `grant-peer` / `revoke-peer` wire ops and `Client.GrantPeer` /
  `RevokePeer` expose rotation to `agent -op grant-peer -peer …`; the
  daemon needs no new flags since `-admins` already exists.
- `Restore` replays `peer-grant` / `peer-revoke` in log order, so the
  allowlist after crash recovery reflects every transition — the audit
  log remains the state-of-record over launch flags.
- `Status().Federation` reports the authorized peers, per-peer admitted
  relay counts (`relayCount`), and reputation merges ingested
  (`repMerges`) — replayed from `relay` / `rep-merge` events, so the
  counters are exact, not sampled.

## Consequences

- An operator can sever a compromised peer over the wire in one `agent`
  invocation without restarting the coordinator.
- Because rotation is audit-logged, a forged on-disk log can rewrite the
  allowlist — but the log's hash chain (`audit.Verify`) already makes
  tampering detectable, and log integrity is a documented assumption of
  the whole recovery path.
- Federation health is inspectable through `agent -op status` →
  `status.federation`: silent peers, relay floods, and rep-merge volume
  are all visible per SPIFFE ID.
- `peer-revoke` replay deletes allowlist entries written by
  `WithFederatedPeers` flags — flags are bootstrap only, the log wins.

## Alternatives considered

- **mTLS CRL/OCSP-style revocation**: real PKI revocation is the endgame
  (queued with the SPIRE integration); application-level rotation is still
  needed anyway since a peer may be legitimate yet decommissioned from the
  federation specifically.
- **Per-peer rate limits instead of revocation**: complements but doesn't
  replace — a fully compromised peer must be removable, not just throttled.
