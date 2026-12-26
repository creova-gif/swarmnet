# ADR 0015 — Negotiation dispute

## Status

Accepted

## Context

ADR 0013's dual-attestation settlement has an asymmetric edge: when one
party attests execution and the counterparty doesn't, the negotiation
sits in `agreed` forever with the lone attestation as implicit evidence
— but nothing formally marks the deal as contested. A burned party has
no on-protocol way to say "this didn't happen," and an `agreed` state
reads identically whether execution is pending, fine, or actively
disputed. Execution contestation is the missing terminal state in the
lifecycle.

## Decision

`neg-dispute` — either party of an `agreed` negotiation may raise a
formal dispute with a free-text reason, transitioning the negotiation
to terminal `disputed`.

- Party-gated (`ErrNotParty`), agreed-gated (`ErrNegNotOpen`) — a
  pre-agreement walk-away is `neg-decline`, not a dispute.
- Disputing does not erase evidence: `SettledBy`, `Attestations`, and
  the audit trail remain; `DisputedBy`/`DisputeReason` are added to
  `NegotiationInfo` so a lone attestation followed by a dispute reads
  exactly as the contestation it is.
- The audit payload is `negID|peerSPIFFE|hex(reason)` — hex encoding
  keeps free-text reasons delimiter-safe and replay deterministic.
- Terminal: no further ops accepted; the dispute itself is idempotent
  (a second dispute hits the agreed-gate).
- Resolution is deliberately out of scope — arbitration, refunds, and
  re-execution are off-protocol concerns; swarmnet's job is a durable
  contested record both sides can point at.
- Wired: `BoundSession.Dispute`, `Client.DisputeNegotiation`,
  `agent -op neg-dispute -neg <id> -reason`, evals `neg-dispute` op,
  console `disputed` tag (penalty styling).

## Consequences

- The negotiation lifecycle is now complete: `open → agreed → settled
  | disputed`; `open → declined | expired`. Every terminal outcome has
  a first-class state.
- Dispute + lone attestation composes into a legible dispute dossier:
  who claimed execution (signed), who contests, and why — all
  verifiable offline under ADR 0014.
- No timer: unlike TTL expiry, dispute is an explicit party action —
  an `agreed` negotiation can remain pending indefinitely by design
  (execution has no protocol deadline).

## Alternatives considered

- **Dispute from `open` too** — rejected: `neg-decline` already exits
  pre-agreement; a dispute without an agreement has nothing to contest.
- **Auto-dispute on lone attestation after timeout** — rejected:
  attestation-then-silence is a valid pending-execution state;
  auto-transitioning it to `disputed` would fabricate contestation no
  party asserted.
- **Resolution states (`resolved`, `refunded`)** — rejected: requires
  modeling remedies the protocol deliberately doesn't perform.
