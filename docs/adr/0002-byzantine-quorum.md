# ADR 0002: Byzantine Quorum with Equivocation Nullification

**Status:** Accepted
**Date:** 2026-12-13

## Context

Auction outcomes are ratified by agent votes. Up to `f = floor((n-1)/3)`
agents may be Byzantine: they can vote for forged results, sign nothing, or
equivocate — cast conflicting votes for different digests.

## Decision

`pkg/consensus.Verify` counts a result ratified when at least `n - f` signed
votes agree on its digest. Semantics:

- Votes must verify against the voter's registered ed25519 public key.
- A duplicate vote for the *same* digest is counted once, not flagged.
- A second vote for a *different* digest (equivocation), a dissenting digest,
  or an invalid signature marks the agent Byzantine — **all** of its votes
  are nullified, and an `equivocation`/`penalty` event lands in the audit
  log as evidence.

## Consequences

- Safety holds while honest agents are ≥ n−f: equivocators can never dilute
  honest agreement because their first vote dies with the second.
- The quorum boundary is exact: at 20 agents / 6 faulty, 14 agreeing votes
  ratify — the demo asserts this boundary.
- Detecting equivocation requires seeing both votes, so vote gossip must be
  reliable; a partitioned equivocator may go undetected (documented residual
  risk in `docs/THREAT_MODEL.md`).

## Alternatives considered

- Full PBFT prepare/commit phases — stronger liveness guarantees but far
  more protocol machinery; the verifier is a ratification layer, not a
  replication engine.
- Simple majority — unsafe above 25% adversarial share.
