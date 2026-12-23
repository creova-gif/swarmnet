# ADR 0009 — Auction cancel

## Status

Accepted

## Context

`Close` requires at least one valid reveal (`ErrNoBids`), so an auction
that attracts no bids could never be retired — it occupied the
`MaxOpenAuctions` cap forever with no operator recourse except a
restart. There was also no way to withdraw an auction the opener no
longer wants before bids arrive.

## Decision

`Coordinator.Cancel(auctionID)` retires an open auction without
settlement: it removes the `open`/`openers` entries and drops any
commits and reveals for that ID (a cancelled ID may later be reopened
as a fresh round, consistent with reopen-after-close semantics). A
settled auction cannot be cancelled (`ErrAuctionClosed`) — results are
terminal and non-repudiable.

Session-level `cancel` uses the same `closeable` gate as `close`: the
recorded opener or an admin. Cancellations are audit-logged (`cancel`
event carrying the auction ID) and replayed by `Restore`, so crash
recovery does not resurrect retired auctions.

## Consequences

- The lifecycle is now closed: every open auction has a retirement
  path, and `MaxOpenAuctions` cannot be permanently exhausted by
  no-bid auctions. `cancel-empty-auction` evals fixture +
  `TestCancelAuction`/`TestCancelFreesOpenCap` pin the behavior.

## Alternatives

- **Auto-expiry by time**: TTL on open auctions. A reasonable
  follow-up, but a sweeper introduces clock dependence into replayed
  state; explicit cancel is deterministic and sufficient.
- **Allow zero-bid `Close`**: produces a meaningless ConsensusResult
  and weakens the settlement invariant.
