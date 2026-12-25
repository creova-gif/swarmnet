# 0013: Negotiation settlement via dual attestation

Status: Accepted

## Context

ADR 0007's negotiation lifecycle ends at `agreed`: the `Agreement` records
what the parties *intended* — price and terms — but nothing records whether
the deal was *executed*. The negotiate→settle loop has no terminal record:
a deal that was struck and a deal that was fulfilled are indistinguishable
in `status`, in the audit log, and to a federation peer replaying history.

The obvious alternative — single-party settle — is unsafe: whichever side
moves first could mark a deal "done" while the counterparty disputes it,
and the log would back the claim unconditionally.

## Decision

A `neg-settle` op attests execution. Settlement requires **dual
attestation**: the negotiation transitions `agreed → settled` only after
both parties (the `peers` SPIFFE pair) have attested.

- Each `neg-settle` records the caller's attestation in the audit log
  (`neg-settle` event: `negID|peerSPIFFE`) and exposes it via
  `NegotiationInfo.SettledBy` — a lone attestation is durable evidence in
  a dispute ("A claims done, B never confirmed").
- `settled` is terminal: no offers, accepts, declines, or further settles.
- Attestation is party-gated on the mTLS identity (`ErrNotParty`), requires
  `agreed` (`ErrNegNotOpen`), and is idempotent per party.
- `Restore` replays `neg-settle` events, reconstructing the attestation
  set and the settled state.

`BoundSession.Settle` / `Client.SettleNegotiation` / `agent -op neg-settle`
are wired the same as the other negotiation ops.

## Consequences

- The lifecycle is now `open → agreed → settled` (with `declined` and
  `expired` as failure terminals) — every state reachable in `status`,
  every transition audit-logged and crash-safe.
- Settlement is a *claim of execution*, not a transfer primitive: swarmnet
  attests the parties said it happened; payment/delivery rails are out of
  scope by design.
- A party that attests early and is then disappointed has already created
  evidence against itself — the asymmetric cost deters premature claims.

## Alternatives considered

- **Single-party settle** — rejected: lets either side close the book
  unilaterally.
- **Implicit settle on accept** — rejected: collapses intent and execution
  into one record; disputes become indistinguishable.
- **Attestations signed like offers** — deferred: session binding on mTLS
  identity suffices for the record; signed attestations would enable
  portable third-party proofs and remain a possible follow-up.
