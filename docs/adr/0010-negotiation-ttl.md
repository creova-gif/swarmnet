# ADR 0010 — Negotiation time-to-live

## Status

Accepted

## Context

`WithMaxNegRounds` (ADR 0007) bounds negotiation length by turns, but a
negotiation whose counterparty goes silent after zero or one rounds
stays `open` forever — the same resource-leak class ADR 0009 fixed for
no-bid auctions. ADR 0009 rejected time-based expiry for auctions
because "a sweeper introduces clock dependence into replayed state";
for negotiations the leak is real enough to accept a clock, provided
the dependency is made deterministic for replay.

## Decision

Each negotiation carries an absolute `deadline` (unix-nano, 0 = never)
set at `neg-open` time: the coordinator default `WithNegTTL`, or a
per-negotiation override carried on the `neg-open` request. The
deadline is written into the `neg-open` audit payload as a fifth field
(`id|initiator|responder|capability|deadline`); `Restore` parses it
back, so a replayed coordinator expires the same negotiations at the
same wall-clock instant — 4-field payloads from pre-TTL logs decode
with deadline 0.

Expiry fires two ways:

- **Touch-expire**: any op (`neg-offer`/`neg-accept`/`neg-decline`)
  against a negotiation past its deadline marks it `expired` and
  returns `ErrNegExpired` — deterministic and replay-consistent.
- **Sweep**: `Coordinator.SweepNegotiations()` retires all overdue
  open negotiations; `swarmnetd -neg-ttl` runs it every 30 s so silent
  sessions do not wait for a touch.

`NegotiationInfo.Deadline` exposes the deadline through `status` (and
the console); expiry transitions are audit-logged as `neg-expire`.

## Amendment (post-release)

The deadline now bounds the whole live session — `open` **and** `agreed`
— not just the bargaining phase. `WithMaxOpenNegotiations` counts both
states as live, so an agreed-but-never-settled negotiation would
otherwise hold a slot forever; silent execution is the same leak one
phase later. `settle`/`dispute` now touch-expire like other ops, and
`SweepNegotiations` covers `agreed`. Operators needing long execution
windows set a longer TTL (`-ttl` per open).

## Consequences

- Negotiations now have two complementary liveness bounds: rounds
  (active non-convergence) and wall clock (silent counterparty).
- Replay is deterministic *given the same log*: the deadline is log
  data, not recomputed at restore. The expiry *transition* depends on
  when ops/sweeps run, but so did `neg-expire` under the round cap —
  the log records the transition itself.
- `TestNegotiationTTL` covers touch-expire and sweep; the
  `neg-ttl-expired` evals fixture pins the wire-visible behavior;
  `TestNegotiationOverMTLS` covers the no-TTL path.

## Alternatives

- **Explicit `neg-cancel` op only**: mirrors `cancel` for auctions, but
  an absent counterparty cannot be counted on to cancel — the leak
  needs a time bound.
- **Relative TTL replayed from open-time**: restores would recompute a
  deadline that differs from the original if the clock moved; storing
  the absolute deadline in the log removes that divergence.
