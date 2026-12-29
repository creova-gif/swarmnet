# 0018: Agreement→fulfillment-auction chaining

Status: Accepted

## Context

ADR 0013 closes the negotiate→settle loop with a terminal record, and
ADR 0017 anchors signed deliverables to the deal — but nothing connects
an agreement back to the market mechanism. A negotiated price is the
strongest demand signal the protocol produces, yet today it dead-ends:
parties that want execution *sourced* — not just attested — must open an
unrelated `open` auction by hand, with no protocol-visible link to the
deal whose terms it serves, and no enforcement that bids respect the
price already agreed.

Deferred in ADR 0013 as "fulfillment auction auto-chaining": a settled
deal spawning the execution auction for its terms.

## Decision

A `neg-chain` op lets any party to an `agreed` or `settled` negotiation
open an auction bound to that agreement — the execution auction for the
deal's terms.

- **Bound terms.** The spawned auction inherits the agreement's
  `Capability` as its required capability, and the agreement's `Price`
  becomes a **reserve ceiling**: reveals above it are rejected with
  `ErrBidOverReserve` at admission (commitments may still seal them —
  sealed bids cannot be screened until revealed). The auction cannot
  clear above the negotiated price.
- **Party-gated, explicit trigger.** The caller must be a negotiation
  party (same mTLS binding as `neg-settle`); the calling SPIFFE becomes
  the auction opener, so only that party or an admin closes it.
  `agreed` and `settled` states admit chaining; `open`, `declined`,
  `expired`, and `disputed` do not — a contested deal does not silently
  source fresh execution under disputed terms.
- **Bidirectional link.** `NegotiationInfo.Chained` lists spawned
  auction IDs; `AuctionInfo.Negotiation` + `AuctionInfo.Reserve` record
  the source deal and ceiling. Multiple chains per negotiation are
  allowed — successive execution rounds for the same terms.
- **Audit.** `neg-chain` logs `neg|auction|peer|reserve`; the auction
  itself logs the ordinary `open` event (capability + opener +
  deadline). Replay rebuilds the auction from `open` and the link plus
  reserve from `neg-chain`, keeping both crash-safe.

`BoundSession.Chain` / `Client.ChainNegotiation` / `agent -op neg-chain`
are wired like the other negotiation ops.

## Consequences

- The lifecycle now reads end-to-end: negotiate → agree → **chain →
  competitive execution (≤ price)** → fulfill → settle. The negotiated
  price becomes enforceable protocol state, not just an audit record.
- Reserve rejection is admission feedback, not fraud — over-reserve
  reveals error with no reputation penalty; the sealed commitment still
  stands (a bidder cannot re-commit lower in the same round — correct
  sealed-bid semantics).
- Reserve lifecycle follows the auction's: set on `neg-chain`, dropped
  on cancel/expire/reopen, retained after close for status visibility.

## Alternatives considered

- **Auto-spawn on the last settle attestation** — the phrasing ADR 0013
  deferred — rejected: settlement is terminal evidence and must not
  depend on open-auction slot availability (a spawn that fails under
  `WithMaxOpenAuctions` makes `settled` non-deterministic to replay);
  the opener identity is ambiguous (no transport identity exists at
  that point); and it manufactures auctions nobody asked for — direct
  fulfillment (`neg-fulfill`) without market sourcing is legitimate.
  An explicit op keeps the trigger party-chosen and replay-deterministic.
- **Link without a reserve ceiling** — rejected: a bare association is
  forgeable decoration (any caller could claim any auction is "for" a
  deal). Binding capability *and* price makes the spawned auction
  verifiably an execution auction for the agreed terms.
- **Bids above reserve revealed but excluded at close** — rejected:
  silent losing is worse than admission feedback, and keeping
  un-winnable reveals dirties the result record.
