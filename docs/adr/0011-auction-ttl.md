# ADR 0011 — Auction time-to-live

## Status

Accepted

## Context

ADR 0009 rejected time-based expiry for open auctions ("a sweeper
introduces clock dependence into replayed state") while noting it as a
reasonable follow-up. ADR 0010 then solved the replay-determinism
problem for negotiations by recording the absolute deadline in the
audit payload; the same leak shape remains for auctions: an opened
auction whose opener never returns holds a `MaxOpenAuctions` slot
until someone cancels it.

## Decision

Each open auction carries an absolute `deadline` (unix-nano, 0 =
never) set at `open` time: the `WithAuctionTTL` coordinator default or
a per-auction override on the `open` request (`request.TTL`, shared
with `neg-open`). The deadline is appended to the `open` audit payload
as a fourth field (`id|capability|opener|deadline`); `Restore` parses
it back, and 3-field pre-TTL payloads decode with deadline 0 — the
same replay contract as `neg-open`.

Expiry mirrors `cancel` semantics: the open entry, opener record, and
any commits/reveals are dropped, the `MaxOpenAuctions` slot is freed,
the auction is marked in `expired` so later ops return
`ErrAuctionExpired` (distinct from `ErrAuctionNotOpen`), and the ID may
be reopened as a fresh round. It fires two ways — touch-expire inside
`Commit`/`Reveal`/`Close`/`Cancel`, and `SweepAuctions`, which
`swarmnetd -auction-ttl` runs on the shared 30 s sweeper. Every
transition is audit-logged as `expire` and replayed.

Settled auctions are terminal and never expire: `touchExpireAuction`
short-circuits on `closed`, and `SweepAuctions` skips them — a
deadline can never invalidate a `ConsensusResult`.

`AuctionInfo.Deadline` (and `NegotiationInfo.Deadline`, which ADR 0010
specified but which was omitted in its commit) surface through
`status` and the console.

## Consequences

- The auction lifecycle is now closed without operator intervention:
  every open auction retires by settlement, cancel, or deadline.
- Bids lodged against an auction that later expires are dropped like
  cancelled bids — callers observe `ErrAuctionExpired` on the next op.
- `TestAuctionTTL` covers touch-expire/sweep/reopen,
  `TestAuctionTTLDefaultAndSettled` the terminal-settlement
  invariant, `TestAuctionTTLRestore` replay; the
  `auction-ttl-expired` fixture pins wire-visible behavior (21 v2
  fixtures).

## Alternatives

- **Auto-settle on expiry**: run Vickrey settlement on whatever bids
  arrived. Surprising clearing prices from a truncated bid pool and a
  much larger blast radius — explicit close by the opener remains the
  only settlement path.
- **Expiry as `closed` instead of removal**: preserves the deadline in
  status forever but pins the ID; reopen-as-fresh-round matches
  cancel semantics and keeps the cap honest.
