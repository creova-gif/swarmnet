# Changelog

## [0.9.0] - 2026-12-29

### Multi-party negotiation (ADR 0016)
- `neg-mopen` wire op + `Client.OpenNegotiationMulti` +
  `agent -op neg-mopen -parties a1,a2,spiffe://…`: sessions of 2–8
  counterparties — offers rotate round-robin, `neg-accept` collects
  unanimous consent (a counter-offer resets acceptances), `neg-settle`
  requires every party's attestation, any party may decline/dispute;
  bilateral `neg-open` is the n=2 case with unchanged semantics
- Bare-SPIFFE counterparty slots bind per slot: agent identity +
  capability enforced at first offer (pending-party generalization
  of ADR 0008)
- `WithMaxNegParties` / `swarmnetd -max-neg-parties` (default 8)
  bounds the consent surface; `a2a.Agreement.Parties` lists all
  bound agents
- `NegotiationInfo`: `Peers` → all party SPIFFEs, `Parties` → bound
  agent IDs; console renders the full party chain; `neg-pull`
  party-gates on the full set

### Fulfillment bridge (ADR 0017)
- `a2a.Fulfillment` + `neg-fulfill` op +
  `agent -op neg-fulfill -hash <sha256-hex> -uri <locator>`: a signed
  record binding a deal to a deliverable digest + optional locator —
  attaches on `agreed`/`settled`/`disputed` (evidence, not a state
  transition), verifies against the party card, replays via
  `neg-fulfill` audit events, surfaces in
  `Status().Negotiations[].Fulfillments`
- Forged or misclaimed fulfillment signatures → `ErrBadFulfillSig`
  + reputation penalty, same as forged offers
- 5 new evals v2 fixtures (28 total): unanimous consent, counter-reset,
  pending-party bind, party cap, fulfillment lifecycle

### Agreement→fulfillment-auction chaining (ADR 0018)
- `neg-chain` wire op + `BoundSession.Chain` +
  `Client.ChainNegotiation` + `agent -op neg-chain -neg N -auction A`:
  any party to an `agreed`/`settled` negotiation opens an execution
  auction bound to the deal — inherits the agreement's capability,
  enforces the agreed price as a **reserve ceiling** (reveals above it
  → `ErrBidOverReserve`), caller recorded as auction opener; disputed,
  declined, expired, and still-open negotiations cannot chain
- Bidirectional link: `NegotiationInfo.Chained` ↔
  `AuctionInfo.Negotiation` + `AuctionInfo.Reserve`; audit `neg-chain`
  event replays link + ceiling (the auction itself replays via `open`)
- Multiple chains per negotiation for successive execution rounds;
  reopening a chained auction ID severs the back-link
- 4 new evals v2 fixtures (32 total): chained execution with reserve
  rejection, party gating, open-state gate, disputed gate

## [0.8.0] - 2026-12-25

### Negotiation concurrency cap + live-open guard
- `WithMaxOpenNegotiations` / `swarmnetd -max-neg`: concurrent live
  (open or agreed) negotiations capped — closes the `neg-open` spam
  vector auctions already guarded via `WithMaxOpenAuctions`; terminal
  states free their slot (`ErrThrottle` at cap)
- Live-duplicate gate: re-`neg-open` on an open or agreed ID is now
  rejected instead of silently resetting the session's state;
  reopening a terminal ID still starts fresh
- `-neg-ttl` deadline now bounds the whole live session — `agreed`
  negotiations that never settle/dispute expire too (ADR 0010
  amendment); `settle`/`dispute` touch-expire like other ops
- `WithMaxAgents` / `swarmnetd -max-agents`: registration cap — closes
  register-flooding with freshly minted SPIFFE identities (per-agent
  rate limits can't catch it: each new identity gets a fresh budget);
  re-registering an existing agent is an update, not a new slot
- `swarmnetd -max-open` / `-max-bids`: the auction caps operators
  already had in-process (`WithMaxOpenAuctions`,
  `WithMaxBidsPerAuction`) are now daemon flags too — every live
  resource surface is operator-bounded

### Negotiation dispute (ADR 0015)
- `neg-dispute` op: either party of an `agreed` negotiation raises a
  terminal `disputed` state with a free-text reason — formalizes the
  contestation a lone attestation only implied
- Evidence preserved: `SettledBy`/`Attestations` survive; `DisputedBy`/
  `DisputeReason` added to `NegotiationInfo`; audit payload hex-encodes
  the reason for delimiter-safe deterministic replay
- Party-gated (`ErrNotParty`), agreed-gated (`ErrNegNotOpen`), terminal
- `BoundSession.Dispute`, `Client.DisputeNegotiation`,
  `agent -op neg-dispute -neg <id> -reason`; console `disputed` tag
- `TestNegotiationDispute` + `TestNegotiationDisputeRestore` +
  `neg-dispute` fixture — 23 v2 fixtures

## [0.7.0] - 2026-12-25

### Live LLM baseline (process-power M3)
- `benchmarks -baseline live` executed against local Ollama `medgemma:4b`
  (OpenAI-compatible endpoint, temperature 0, reproducible): auction
  6.65 vs LLM 14.33 avg cost/task = 53.6% savings, 100% vs 0% award
  accuracy, 100 tasks seed 42 → `benchmarks/results/latest-laboratory.json`

### Live SPIRE smoke harness
- `scripts/spire-smoke/run.sh`: repeatable live verification for ADR 0012 —
  spire-server + spire-agent 1.16.1 containers, `unix:path` workload
  attestation, full negotiate→agree→settle loop over SPIRE-issued SVIDs
- `swarmnetd` startup line no longer claims a dev CA on the SPIRE path

### Signed settlement attestations (ADR 0014)
- `a2a.Attestation` — ed25519 over `negID|peerSPIFFE`, verified against
  the attesting party's capability card; `neg-settle` accepts an
  optional attestation (`ErrBadAttestSig` + reputation penalty on
  forgery), retained in `NegotiationInfo.Attestations` as portable
  third-party proof of execution; signature rides the `neg-settle`
  audit payload so `Restore` reconstructs identical proofs
- `agent -op neg-settle` signs with `-key` by default; unsigned
  session-bound attestation remains valid (`Client.SettleNegotiation(id, nil)`)

### Negotiation settlement (ADR 0013)
- `neg-settle` op: an `agreed` negotiation transitions to terminal
  `settled` only after BOTH parties attest execution — a lone attestation
  is recorded and exposed via `NegotiationInfo.SettledBy` as dispute
  evidence
- Party-gated (`ErrNotParty`), agreed-gated (`ErrNegNotOpen`), idempotent;
  `neg-settle` audit events replayed by `Restore`
- `BoundSession.Settle`, `Client.SettleNegotiation`,
  `agent -op neg-settle -neg <id>`; console renders `settled`
- 22 v2 evals fixtures (`neg-settle`); `TestNegotiationSettle` +
  `TestNegotiationSettleRestore`

## [0.6.0] - 2026-12-24

### Added

- **Negotiation time-to-live** (ADR 0010): `WithNegTTL` coordinator
  default + per-`neg-open` override; absolute deadline recorded in the
  audit log for deterministic replay, touch-expire on ops +
  `swarmnetd -neg-ttl` 30 s sweeper; `Deadline` on `NegotiationInfo`/
  console; `Client.OpenNegotiationTTL`, `agent -op neg-open -ttl`;
  `TestNegotiationTTL` + `neg-ttl-expired` fixture
- **Auction time-to-live** (ADR 0011): `WithAuctionTTL` coordinator
  default + per-`open` override on the shared `request.TTL` field;
  deadline in the `open` audit payload (4-field, legacy 3-field decodes
  as never); expiry retires the auction like `cancel` — bids dropped,
  open-cap slot freed, `ErrAuctionExpired` on later ops, ID reopenable;
  settled auctions are terminal and never expire;
  `swarmnetd -auction-ttl` shares the 30 s sweeper; `Deadline` on
  `AuctionInfo`; `Client.OpenTTL`, `BoundSession.OpenTTL`,
  `agent -op open -ttl`; `TestAuctionTTL`{,`DefaultAndSettled`,
  `Restore`} + `auction-ttl-expired` fixture (21 v2 fixtures)
- **SPIRE workload API integration** (ADR 0012, first non-stdlib dep —
  `go-spiffe/v2` v2.5.0 keeps the Go 1.23 floor): `-spire-socket` on
  `swarmnetd`/`agent` sources SVIDs from a SPIRE agent with live
  per-handshake rotation; `transport.SPIRESource` produces server/
  client TLS configs, `NewServerTLS` admits caller-built configs,
  SVID-derived identity (explicit `-spiffe` mismatches fail at
  startup); DevCA remains the default for tests and local dev;
  `TestSPIRESourceBadSocket` + `TestNewServerTLSConfigInjection`

## [0.5.0] - 2026-12-23

- Bilateral negotiation (ADR 0007): `a2a.Offer`/`a2a.Agreement` +
  `neg-open`/`neg-offer`/`neg-accept`/`neg-decline` ops — two registered
  agents alternate signed offers through the coordinator with enforced
  turn alternation, signature-verified rounds, terminal
  agreed/declined/expired states, and `WithMaxNegRounds` liveness
  bounds; forged offers decay reputation. All transitions audit-logged
  and replayed by `Restore` (`TestNegotiation*`,
  `TestNegotiationOverMTLS`, `neg-*` evals v2 fixtures)
- `Status().Negotiations` + console Negotiations panel — parties, state,
  rounds, standing/agreed price
- `agent -op neg-open -neg … -counter …` / `neg-offer -round … -price …`
  / `neg-accept` / `neg-decline`
- Admin-gated peer rotation: `grant-peer`/`revoke-peer` wire ops mutate
  the federated-peer allowlist at runtime — restricted to `WithAdmins`
  identities (`ErrNotAdmin`), audit-logged as `peer-grant`/`peer-revoke`,
  and replayed by `Restore` so rotation survives crash recovery (ADR 0006,
  `TestPeerRotation`, `TestPeerRotationOverMTLS`)
- `Client.GrantPeer`/`RevokePeer` + `agent -op grant-peer|revoke-peer
  -peer spiffe://…` — no new daemon flags, uses the existing `-admins`
  allowlist
- `Status().Federation`: authorized peers, per-peer admitted relay
  counts, and reputation merges ingested — counters replay from the audit
  log (`TestFederationStatus`)
- Federated negotiation (ADR 0008): `neg-open` accepts a bare
  `spiffe://` responder — a pending responder binds its agent identity
  on its first offer, capability-checked at bind time; `neg-relay` wire
  op + `federation.RelayOffer` lets an authorized peer coordinator
  inject a responder's (card, signed offer) pair so agents behind a
  trust boundary negotiate without dialing the host
  (`TestPendingResponder`, `TestNegRelayOffer`,
  `TestFederatedNegRelayOverMTLS`)
- Negotiation courier ops: `neg-out` lodges a locally verified signed
  offer at the home coordinator for forwarding to the host (`PeerSet`
  resolution + `DialExpect` pinning via `Server.NegOutHandler`);
  `neg-pull` proxies remote negotiation state back, returned only to
  the negotiation's own parties (`TestFederatedNegCourierOverMTLS` —
  responder negotiates end-to-end without dialing the host);
  `Client.OutboundOffer`/`PullNegotiation`, `agent -op neg-out|neg-pull
  -host spiffe://…`; `PeerSet.AddrOf`
- `pkg/sim` negotiation scenario: 10 buyer/seller pairs run
  monotone-concession strategies through the real coordinator —
  agreements always land inside the zone of possible agreement,
  no-overlap pairs decline, audit chain verifies
  (`TestNegotiationConvergence`)
- Auction cancel (ADR 0009): `cancel` wire op + `Client.Cancel` +
  `agent -op cancel` retires an open auction without settlement —
  the only retirement path for no-bid auctions, which `Close` rejects
  (`ErrNoBids`); opener/admin-gated, audit-logged, replayed
  (`TestCancelAuction`, `TestCancelFreesOpenCap`,
  `cancel-empty-auction` fixture); 3 new evals v2 fixtures

## [0.4.0] - 2026-12-16

- `peers` wire op: coordinators advertise their outbound federation
  targets to authorized federated peers only (`PeersHandler` +
  `federation.PeerListHandler` gated on `Coordinator.IsPeer`,
  `Client.Peers`) — `TestPeerDiscoveryOverMTLS`
- `federation.PeerSet`: deduped, self-excluding, capped (256) outbound
  target set; `swarmnetd` gossip-merges discovered targets every
  `-peer-interval`. Discovery widens the dial set only — inbound relay
  authorization stays operator-configured (ADR 0005)
- `swarmnetd -accept-peers`: inbound-only federated-peer authorization
  (relay/rep/peers) for coordinators not in the outbound dial set
- `transport.DialExpect`: federation dials now pin the peer's SPIFFE ID
  to the server SVID URI SAN — an endpoint at an advertised address can't
  impersonate a different coordinator
- `evals/fixtures/v2`: op-sequence fixture format (per-op expected errors,
  coordinator options) — 12 edge cases covering lifecycle gates,
  capability checks, commit–reveal binding, throttles, trust-domain
  registration
- `pkg/auction`: reopening a settled auction now drops stale
  commits/reveals/results instead of carrying old bids into the new
  round — mirrored in `Restore` replay (`TestReopenStartsFresh`,
  `reopen-after-close` fixture)

## [0.3.0] - 2026-12-14

- `pkg/auction` — `Status()` snapshot + `Restore`: crash recovery rebuilds
  registry, auctions, results, and reputation from the replayed audit log
  (register events now persist the full signed card so pubkeys survive);
  `swarmnetd -audit` wires it at boot
- `pkg/transport` — `status` wire op + `Client.Status()`; `rep` op for
  pushing signed reputation snapshots via a server `SnapshotHandler` hook
- `cmd/swarmnet` — `audit replay` subcommand: verifies the hash chain and
  prints the event timeline
- `swarmnetd` — `-ops` listener (`/healthz`, `/status`), `-console` live
  dashboard (`pkg/console`: embedded page + `/api/status`, `/api/audit`),
  `-spiffe`, `-ca`/`-ca-key` shared-CA loading, and `-peers`/
  `-peer-interval` auto-federation (periodic bid relay + signed reputation
  snapshot push; verified live between two daemons)
- `pkg/federation` — `SnapshotHandler` (snapshot CoordinatorID bound to the
  mTLS peer, signature-verified, merge-min) + `PushSnapshot`
- `pkg/llm` — OpenAI-compatible chat client over stdlib net/http +
  `PickAgent` pricing oracle; `benchmarks -baseline live` runs the
  LLM-wrapper baseline against a real API (tier `laboratory`; model
  baseline stays the default)

## [0.2.0] - 2026-12-13

- `pkg/audit` — durable persistence: JSONL sink + verified replay
  (`Load`/`Sink`); `swarmnetd -audit` replays at boot and fsyncs each event
- `swarmnetd` — graceful shutdown on SIGINT/SIGTERM
- `pkg/auction` + `pkg/federation` — federated bid relay: authorized peer
  coordinators push (card, commitment, reveal) triples across trust domains;
  every entry re-verified at the host (peer trust limited to liveness),
  covered by `TestFederatedRelayOverMTLS`
- `pkg/auction` — lifecycle ownership: wire-opened auctions settle only for
  the opener's SPIFFE identity or an authorized admin (`WithAdmins`,
  `TestSessionLifecycleBinding`)
- ADR 0004 (federation trust model)
- `docs/strategy/moat_register.yaml` — network-effects moat at honest M2

## [0.1.0] - 2026-12-13

First working release: the A2A auction & consensus protocol, tested
end-to-end between separate OS processes over mTLS.

### Protocol core

- `pkg/a2a` — ed25519-signed CapabilityCard / TaskBid / ConsensusResult,
  SPIFFE ID validation, fuzzed decode path
- `pkg/auction` — commit–reveal Vickrey coordinator: lifecycle gates,
  capability matching, deterministic tie-break, dedup, throttle caps,
  per-identity rate limiting, reputation decay + recovery
- `pkg/consensus` — Byzantine n−f quorum; equivocators lose all votes,
  identical rebroadcasts counted once, evidence audit-logged
- `pkg/audit` — hash-chained append-only log; signature-bearing reveal
  records make outcomes fully reconstructable
- `pkg/transport` — mTLS SVID attestation (URI SAN → BoundSession), NDJSON
  wire server + client, DevCA for local SVID issuance
- `pkg/federation` — signed reputation snapshots, merge-min sharing,
  trust-domain isolation (`WithTrustDomain`)

### Binaries

- `cmd/swarmnet` — in-process demo (20 agents, 30% Byzantine, quorum vote)
- `cmd/swarmnetd` — coordinator daemon over mTLS
- `cmd/agent` — agent client with persistent signing key

### Verification

- Benchmarks (seeded, tier-tagged `synthetic`): 61.5% cheaper than static
  round-robin, 23.9% than modeled LLM baseline, 100% award accuracy,
  ~1.7–3.6ms dispatch
- `evals/fixtures/v1` — 4 edge-case fixtures + provenance manifest
- Every named gate in `docs/THREAT_MODEL.md` has a real test or CI step
- ADRs 0001–0003 in `docs/adr/`

### Known limitations (honest)

- Benchmarks are synthetic-tier; the LLM baseline is a statistical model,
  not a live implementation
- SVID issuance is dev-CA; SPIRE workload API integration is queued
- Reputation syncs cross-coordinator via signed snapshots; federated
  bidding landed post-tag (see Unreleased)
