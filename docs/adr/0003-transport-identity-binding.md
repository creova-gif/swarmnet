# ADR 0003: Transport-Identity Binding via BoundSession

**Status:** Accepted
**Date:** 2026-12-13

## Context

A signed CapabilityCard proves key possession, but nothing prevents a
transport peer from *claiming* another agent's SPIFFE identity in protocol
fields. The gap: cryptographic identity in messages vs. authenticated
identity at the connection.

## Decision

Two layers:

1. `auction.BoundSession` — a coordinator view pinned to one
   transport-authenticated SPIFFE ID. `Register`, `Commit`, and `Reveal`
   through the session reject any claim whose SPIFFE ID ≠ the session peer
   (`ErrPeerMismatch`).
2. `transport.Session` — the production attestation source: after an mTLS
   handshake it reads the peer certificate's SPIFFE URI SAN (the SVID) and
   returns the bound session. Certs without a valid `spiffe://` URI SAN are
   rejected (`ErrNoSVID`, `ErrBadSVID`).

## Consequences

- Identity claims are now pinned to connection-authenticated peers;
  cross-identity register/commit/reveal is structurally impossible, not
  merely warned.
- The binding contract is transport-agnostic: anything that yields a
  verified SPIFFE string can produce a session (tests use an in-process
  ed25519 CA).
- SPIRE workload-API issuance and SVID rotation remain deployment work; the
  code path consumes standard X.509 SVIDs already.

## Alternatives considered

- Sign every message with the SVID key — doubles crypto per op and still
  needs a transport check for replay; the session check is cheaper.
- Application-level token auth — reintroduces bearer-token theft; mTLS SVIDs
  are non-exportable workload identity.
