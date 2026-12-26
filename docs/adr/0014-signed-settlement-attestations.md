# ADR 0014 — Signed settlement attestations

## Status

Accepted

## Context

ADR 0013 made settlement dual-attested but session-bound: a `neg-settle`
op proves only that the mTLS-authenticated party claimed execution, and
the evidence lives solely on the host coordinator. A party disputing
execution off-coordinator — to an arbiter, an auditor, or the counter-
party's home coordinator under federation — has nothing portable to
present. The ADR deferred signed attestations ("signed like offers") as
a possible follow-up; this is that follow-up.

## Decision

`a2a.Attestation{NegotiationID, Peer, Signature}` — ed25519 over the
canonical payload `negotiationID|peerSPIFFE`, verified against the
attesting party's registered `CapabilityCard` (the same key binding as
offers).

- `neg-settle` accepts an optional `Attestation` (`request.Attestation`,
  `Client.SettleNegotiation`, `BoundSession.Settle`). A provided
  attestation must name this negotiation and this session's SPIFFE
  identity, and must verify against the party's card — mismatches and
  forged signatures return `ErrBadAttestSig` and penalize reputation,
  matching offer-forgery handling.
- Signed attestations are retained per peer (`attestSigs`) and exposed
  in `NegotiationInfo.Attestations` so any third party can verify the
  settlement offline against the parties' public cards.
- The `neg-settle` audit payload gains a third field — the hex
  signature (`negID|peerSPIFFE|sigHex`). Two-field legacy payloads
  decode as unsigned session-bound attestations; replay reconstructs
  `attestSigs` from 3-field payloads, so a restored coordinator serves
  identical `status` proofs.
- Unsigned (`nil`) attestation remains valid: session binding is
  sufficient for the ledger, signatures add portability. `agent -op
  neg-settle` signs by default with the agent's `-key`.

## Consequences

- Settlement evidence is now portable: a verifier needs only the
  attestation plus the party's published card — no coordinator access,
  no live session.
- Federation composes cleanly: a home coordinator relaying status can
  carry `Attestations` to the remote org without trusting its claim.
- Signature verification happens under the coordinator lock — same
  cost class as offer verification, negligible at this scale.
- An unsigned attestation remains weaker evidence (host could forge the
  audit entry); parties that care about third-party proof should sign.

## Alternatives considered

- **Require signatures** — rejected: forces key plumbing onto callers
  that only need the ledger record, and breaks the shipped unsigned
  wire shape for no security gain on-coordinator.
- **Sign the full agreement** — rejected: an attestation claims *this
  party executed*; binding it to the negotiation ID (which uniquely
  determines the agreement) is sufficient and keeps the payload minimal.
