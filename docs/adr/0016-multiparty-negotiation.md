# ADR 0016: Multi-party negotiation

## Status
Accepted — 2026-12-29

## Context
ADR 0007 shipped strictly bilateral offer/counter-offer sessions and
deferred multi-party negotiations. Real agent work often has more than
two stakeholders — a buyer and several co-contracting providers, or a
prime contractor plus subs — so the lifecycle must generalize without
forking the protocol.

## Decision
The `negotiation` session generalizes from `peers [2]string` to
`parties []string` / `agents []string` (parallel: SPIFFE ID and bound
agent ID per slot). Bilateral sessions are the n=2 case — `neg-open`
keeps its wire shape and produces the identical structure.

- **`neg-mopen` wire op + audit event** opens a session with 2–8
  counterparties (`WithMaxNegParties`, default 8). Each counterparty is
  a registered agent ID (capability checked at open) or a bare SPIFFE
  ID (pending — binds its agent identity on its first offer, capability
  checked at bind, same rule as ADR 0008).
- **Offers stay turn-gated round-robin**: `turn` indexes `parties`
  cyclically; only the on-move party may extend the standing offer, and
  the round counter must match — unchanged liveness bound via
  `WithMaxNegRounds`.
- **Acceptance is unanimous-consent, not turn-gated**: any party except
  the standing offer's author may accept it while it stands. The author
  counts as an implicit acceptor; `agreed` forms when every party has
  accepted. A new offer resets acceptances to {author} — countering is
  dissent by construction. For n=2 this is behavior-identical to the
  turn-gated accept: the sole non-author is always the on-move party.
- **Decline stays unanimous walk-away**: any party may walk; the session
  terminates `declined`. A subset exiting is out of scope — reopen to
  renegotiate a changed party set.
- **Settlement generalizes dual attestation**: `agreed → settled` when
  every party attests; attestations and disputes are unchanged per-party.

## Consequences
- Replay: `neg-open` payloads decode into the same 2-party struct;
  `neg-mopen` adds a comma-joined responder list
  (`id|initiator|p1,p2,…|capability|deadline`). `neg-offer`/`neg-accept`
  replay as before — `neg-accept` records one acceptor per event.
- `a2a.Agreement` gains `Parties []string` (all bound agent IDs);
  `InitiatorID`/`ResponderID` remain populated for bilateral compat.
- `NegotiationInfo.Peers` becomes `[]string` (all party SPIFFEs);
  `Parties []string` reports bound agent IDs; `Responder` still reports
  the first counterparty on bilateral sessions.
- `neg-pull` party gating checks membership in the full party set.

## Alternatives considered
- **Per-party decline/exit**: lets a party leave without killing the
  deal — but then "the agreement" binds a different set than negotiated;
  reopened sessions are the honest answer.
- **Majority/quorum acceptance**: faster convergence but produces
  agreements non-consenting parties never signed up for — the audit
  ledger's claim is that every party to an agreement accepted it.
- **Free-form offers (no turn order)**: loses the deterministic replay
  story and invites offer-storms; round-robin keeps the bounded,
  deterministic state machine.
