# ADR 0007 — Bilateral offer/counter-offer negotiation

## Status

Accepted

## Context

The product is agents negotiating with agents — but the protocol only
shipped single-shot sealed-bid auctions (`open → commit → reveal →
close`), which are one-to-many and price-final. Real negotiation needs
multi-turn bargaining: two agents alternating proposals until one accepts
or walks away. Two designs:

- **Extend the auction**: multi-round commit–reveal cycles. Auctions are
  already sealed-bid by design, but the semantics fight it — Vickrey
  clearing is defined over one sealed round, and "re-opening" only works
  after settlement. Multi-round sealed bidding is a different mechanism
  (it leaks nothing per round, which is also weaker than offers: parties
  need to *see* proposals to respond to them).
- **A separate negotiation primitive**: offers are revealed immediately
  (they are the negotiation), signed, turn-ordered, and settled by
  explicit acceptance — a fundamentally different terminal rule than
  clearing.

## Decision

Implement bilateral negotiation as a first-class primitive
(`pkg/auction/negotiation.go`, `a2a.Offer`, `a2a.Agreement`):

- `neg-open` declares a session between two registered agents over a
  capability; the responder's card must advertise it.
- `neg-offer` extends the session with a signed `Offer`
  (price + free-form `terms`). The coordinator enforces strict turn
  alternation (`ErrNotYourTurn`), and the coordinator-assigned round
  number is covered by the offer's signature — skipped or replayed
  rounds are rejected. Forged signatures penalize reputation exactly
  like forged bids (`ErrBadOfferSig` → `penalize`).
- `neg-accept` settles on the standing offer into an `Agreement`;
  `neg-decline` walks away; `WithMaxNegRounds` (default 32) expires
  sessions that can't converge — a liveness bound against offer
  ping-pong.
- Only the two parties' mTLS-bound identities may act (`ErrNotParty`);
  there is no admin override — negotiation is agent-to-agent, not
  operator-to-agent.
- Every transition is audit-logged (`neg-open`, `neg-offer`,
  `neg-accept`, `neg-decline`, `neg-expire`) and replayed by `Restore`,
  so agreements are non-repudiable and crash-safe.
- Re-opening a terminal negotiation starts fresh — mirroring auction
  reopen semantics.
- `Status().Negotiations` exposes parties, state, rounds, standing
  price, and agreements; the console dashboard renders them live.

## Consequences

- Two agents can reach a signed, auditable, non-repudiable agreement in
  a bounded number of mTLS-authenticated turns — the "agents negotiating
  with agents" product claim now has a protocol underneath it.
- Negotiation is coordinator-mediated but not coordinator-trusted: every
  offer verifies against the offering agent's registered key, so the
  coordinator cannot forge or alter terms — only mediate ordering.
- Out of scope (noted for later): cross-org negotiation via the
  federation relay, multi-party negotiations, and structured term
  schemas — `terms` is deliberately opaque so domains can layer their
  own semantics without protocol churn.

## Alternatives considered

- **Escrowed/sealed offers per round**: hides offers from the other
  party, which defeats the point — a counter-offer requires seeing what
  you're countering.
- **Unbounded sessions**: a non-converging pair would burn coordinator
  resources forever; the round cap is the same liveness argument as the
  bid/throttle caps.
