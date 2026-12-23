# ADR 0008 — Pending responders and federated offer relay

## Status

Accepted

## Context

ADR 0007's negotiation is coordinator-local: `neg-open` requires the
responder to be a registered agent. Two consequences:

- An org-b agent negotiating with an org-a agent must register directly
  on the org-a coordinator first — fine when it can dial A, but agents
  behind their own coordinator's trust boundary (the reason bid relay
  exists, ADR 0004) cannot.
- The initiator cannot open a negotiation toward an agent that has not
  registered yet — there is no "invite" semantics.

Bid relay already solves the analogous problem for auctions: a peer
coordinator pushes a `(card, commit, reveal)` triple that the host
re-verifies (ADR 0004). Negotiations need the offer analogue.

## Decision

**Pending responders.** `OpenNegotiation`'s responder argument now
accepts either a registered agent ID (unchanged semantics, capability
checked at open) or a bare `spiffe://` ID — a pending responder. The
negotiation records `peers[1]` as that SPIFFE identity immediately; the
agent binding (`n.responder`) is resolved lazily on the responder's
first offer, which must be authored by a card carrying exactly that
SPIFFE ID. A pending responder's capability requirement is enforced at
bind time rather than open time. A responder argument that is neither a
registered agent nor a well-formed SPIFFE ID is still rejected
(`ErrUnregistered`) — typo safety is preserved.

**`neg-relay` wire op.** An authorized federated peer (same
`relayPeers` allowlist gating `relay`) pushes a
`NegOfferEntry{Card, Offer}` into a hosted negotiation. The host:

1. Verifies the card signature and that the card's trust domain equals
   the peer's — a peer can only carry responders from its own domain.
2. Verifies `offer.AgentID == card.AgentID` and the offer signature.
3. Checks the card's SPIFFE ID is exactly the party on move
   (`n.peers[n.turn]`) — relayed offers obey the same turn rule.
4. Registers the card on arrival if unknown (same as bid relay).
5. Applies the pending-responder bind + capability check on the
   responder's first move, then the standing-offer/round/expiry logic
   unchanged.

Relayed offers skip per-agent op throttling — peer volume is governed
by peer trust, same as bid relay. A `neg-relay` audit event counts the
relay for `Status().Federation` observability and is replayed by
`Restore`.

## Consequences

- Cross-org negotiation works without the responder ever dialing or
  registering on the host coordinator: org-a opens toward
  `spiffe://org-b/agent-b0`, org-b's coordinator relays b0's signed
  offers. `TestFederatedNegRelayOverMTLS` proves it end-to-end.
- The pending-responder mechanism also covers "open toward an agent
  that registers later" purely in-domain.
- Responder-side courier shipped as a follow-up in the same release:
  `neg-out` lets a locally registered agent lodge a signed offer at its
  home coordinator — the home coordinator verifies the signature
  against the registered card (same binding as `neg-offer`), then the
  daemon's `NegOutHandler` forwards the `NegOfferEntry` to the host via
  `neg-relay` (host resolved from `PeerSet`, SVID pinned by
  `DialExpect`). `neg-pull` proxies the hosting coordinator's `status`
  back through the home coordinator, returning the one `NegotiationInfo`
  — and only to a session identity that appears in the negotiation's
  `peers` pair, so remote negotiation state is never disclosed to
  non-parties. `TestFederatedNegCourierOverMTLS` proves the full
  round-trip: the responder never dials the host.

## Alternatives

- **Require direct registration** (status quo): works when the responder
  can dial A and its trust domain permits — but excludes the isolated
  case that bid relay was built for.
- **Negotiation hosted per-side, synced**: two state machines kept
  consistent across coordinators — strictly more complex than
  single-host + courier; revisit only if the hosting model proves a
  bottleneck.
- **Card-free relay with prior registration**: requires the responder's
  card to already exist at the host — reintroduces the dependency this
  ADR removes.
