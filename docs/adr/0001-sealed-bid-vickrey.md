# ADR 0001: Commit–Reveal Sealed-Bid Vickrey Auction

**Status:** Accepted
**Date:** 2026-12-13
**Decision owners:** engineering

## Context

Task allocation must be strategy-proof (agents should bid their true cost)
and manipulation-resistant on an untrusted network. First-price auctions
reward shading; open auctions leak bids before close, enabling collusion and
last-mover sniping.

## Decision

`pkg/auction` implements a commit–reveal Vickrey (second-price) coordinator:

1. `Open(auctionID, requiredCapability)` declares the auction and the
   capability bidders must hold.
2. `Commit` stores `sha256(auctionID‖agentID‖price‖eta‖nonce)` per bidder.
3. `Reveal` accepts the full signed bid only if it hashes back to the stored
   commitment.
4. `Close` awards to the lowest revealed price at the second-lowest price;
   ties break deterministically on AgentID.

Lifecycle gates reject commits/reveals on unopened or closed auctions,
duplicate ops, capability mismatches, and invalid signatures. Every
transition appends to the hash-chained audit log, so outcomes are fully
reproducible post-hoc.

## Consequences

- Bidders cannot see competing bids before close (confidentiality until
  reveal).
- Second-price clearing is dominant-strategy incentive compatible.
- Two-round latency is inherent; Close cannot proceed until reveals settle.
- Deterministic tie-break keeps the audit log a complete source of truth.

## Alternatives considered

- First-price open auction — simpler but gameable and leaks bids early.
- On-chain/contract-based settlement — heavier infra than the protocol layer
  warrants at this stage.
