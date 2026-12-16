# ADR 0005 — Federated peer discovery with outbound-only gossip

## Status

Accepted

## Context

Federation targets were purely static: each `swarmnetd` had to be launched
with the full `spiffe@addr` list of every coordinator it should push bids
and reputation to. Adding an org meant reconfiguring every member — the
named "no discovery or automatic propagation layer" gap in the
network-effects risk register. Two designs:

- **Full membership gossip**: discovered peers become fully authorized on
  contact, so the mesh converges without operator input. Simplest for
  operators, but a single compromised coordinator can mint federated-peer
  trust for arbitrary third parties — transitive trust the rest of the
  security model (domain-bound relays, merge-min reputation) deliberately
  avoids.
- **Outbound-only gossip**: peers advertise *candidates*; each daemon dials
  what it learns, but inbound authorization stays operator-configured.

## Decision

Implement the `peers` wire op plus a gossip loop (`federation.PeerSet`,
`transport.Server.PeersHandler`, `Client.Peers`, the `federate` tick in
`swarmnetd`):

- A coordinator answers `peers` with its own outbound target list
  (`spiffe@addr` strings) **only** if the mTLS-authenticated caller is in
  its `WithFederatedPeers` allowlist — the same gate as `relay`. Federation
  topology is coordinator-to-coordinator information, never exposed to
  ordinary agents.
- Each federation tick pushes bids and the reputation snapshot, then asks
  the peer for its list and merges valid, deduplicated, non-self entries
  into the local `PeerSet` (capped at `MaxPeerSet` = 256 so a hostile peer
  cannot grow it into a dial storm).
- Federation dials pin the expected identity: `transport.DialExpect`
  requires the server SVID's URI SAN to equal the peer SPIFFE being
  dialed, so a CA-valid endpoint at an advertised address cannot stand in
  for a different coordinator.
- Discovered entries are **outbound targets only**. They are dialed for
  relay/snapshot pushes, but they are never added to `relayPeers`; inbound
  authorization still comes from `-peers` or the new `-accept-peers` flag
  (inbound-only authorization for coordinators this daemon should not
  dial).

## Consequences

One seed edge suffices to learn the whole mesh: A→B yields B's targets,
then A dials them directly. Whether discovered coordinators *accept* A's
pushes depends on their own allowlist, so mesh formation still requires
each org to authorize the coordinator identities it trusts — gossip
propagates *reachability*, never *trust*. The remaining manual step is a
one-line SPIFFE ID in `-accept-peers`, not a redeployed address book.

## Alternatives rejected

- Auto-authorizing discovered peers for inbound ops — gives any peer the
  power to introduce privileged third parties; breaks the "peer trust is
  limited to liveness" invariant of ADR 0004.
- Serving `peers` to any authenticated SVID — leaks the federation graph
  to every registered agent.
