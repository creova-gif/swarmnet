# swarmnet — Execution Checklist

## Day 1–5 Quickstart — done 2026-12-12 (synthetic tier)

- [x] Define typed A2A CapabilityCard, TaskBid, and ConsensusResult schemas — `pkg/a2a`, ed25519-signed
- [x] Implement Contract-Net sealed-bid auction coordinator + Byzantine-resilient quorum verifier — `pkg/auction` (commit–reveal Vickrey), `pkg/consensus` (n−f quorum, equivocation detection)
- [x] Run 20-agent simulation with 30% deliberately faulty agents verifying >= 90% accuracy retention — `pkg/sim`: 100% correct awards, quorum reached on all 10 tasks
- [x] Measure auction dispatch overhead (< 15ms) and cost savings vs. static routing — 1.7ms/auction dispatch; 61.5% cost savings vs. static round-robin (`benchmarks/results/latest-synthetic.json`)

## Hardening & baselines — done 2026-12-12

- [x] Auction lifecycle: `Open`/close gates, capability matching, dedup commits/reveals, deterministic AgentID tie-break — `pkg/auction`
- [x] SPIFFE ID format validation + uniqueness at registration (transport pinning still queued) — `pkg/a2a.ValidSPIFFE`
- [x] Generic LLM-wrapper baseline in `benchmarks/` (modeled ungrounded estimates): 23.9% cost savings vs. LLM baseline, 100% vs 40% award accuracy
- [x] `evals/`: versioned edge-case fixtures with provenance manifest — `evals/fixtures/v1` (4 fixtures, replayed by `evals_test.go`)
- [x] Volume throttling: per-auction bidder cap + concurrent-open-auction cap — `pkg/auction` options, `TestThrottleLimits`
- [x] CI gates: `TestCoreWithoutEE` step (build+test with `ee/` removed) + secret-redaction grep scan + demo smoke test

## Next — M2 → M3 (Verified Advantage)

- [x] Live baseline adapter: `pkg/llm` OpenAI-compatible client + `benchmarks -baseline live` (tier `laboratory`); needs `OPENAI_API_KEY` to execute — statistical model remains the default
- [x] Transport-identity binding: `BoundSession` enforces peer-SPIFFE == claimed identity — `pkg/auction/session.go`, `TestBoundSessionIdentity`
- [x] mTLS SVID attestation: `pkg/transport` extracts peer SPIFFE ID from verified client cert URI SAN over TLS 1.3 — `TestMTLSSessionBinding`, `TestNoSVIDRejected`
- [x] Network transport: `transport.Server` serves register/open/commit/reveal/close as NDJSON over mTLS TCP — `TestAuctionOverMTLS` (cross-identity reveal rejected on the wire)
- [x] `cmd/swarmnetd`: coordinator daemon with dev-CA bootstrap — `transport.DevCA`/`Issue`, smoke-tested (mTLS LISTEN + ca.pem emitted)
- [x] `transport.Client` + `cmd/agent`: agent binary self-issues dev SVID, persists signing key, runs register/open/bid/settle over mTLS — verified end-to-end between separate OS processes
- [x] Per-identity rate limiting: sliding-window op cap per agent — `WithRateLimit`, `TestPerIdentityRateLimit`
- [x] Reputation decay: violation penalties decay trust, scale the rate limit, floor rejects chronic offenders — `WithReputation`, `TestReputationDecay`
- [x] Reputation recovery: clean ops restore trust, capped at 1 — `WithReputationRecovery`, `TestReputationRecovery`
- [x] Tenant isolation: `WithTrustDomain` pins registration to a SPIFFE trust domain — `TestTenantIsolation`
- [x] Cross-coordinator reputation sharing: signed `federation.Snapshot` + merge-min — `TestReputationSnapshotSharing`
- [x] Federated cross-org bidding via authorized peer relay (ADR 0004; reputation syncs separately)

## Ops & operator surface — done 2026-12-14

- [x] `Coordinator.Status()` + wire `status` op + `Client.Status()` — live snapshot of agents, auctions, results, reputations
- [x] Crash recovery: `Coordinator.Restore` rebuilds registry/auction/result/reputation state from the replayed audit log — `swarmnetd -audit` wires it at boot, `TestStatusRestore`
- [x] `swarmnet audit replay <file>` — verifies the hash chain and prints the event timeline
- [x] Ops endpoints: `swarmnetd -ops :9091` serves `/healthz` + `/status` (JSON)
- [x] Live console: `swarmnetd -console :9090` serves an embedded single-page dashboard + `/api/status` + `/api/audit` — `pkg/console`
- [x] Auto-federation: `swarmnetd -peers spiffe@addr,... -peer-interval 30s` periodically relays open-auction bids and pushes signed reputation snapshots (`rep` wire op, `federation.SnapshotHandler` binds snapshot identity to the mTLS peer); verified live between two daemons on a shared dev CA

## Evals v2 + auction hardening — done 2026-12-16

- [x] `evals/fixtures/v2`: op-sequence fixtures (open/commit/reveal/close with per-op expected errors + coordinator options) — 12 edge cases covering lifecycle gates, capability checks, commit–reveal binding, throttle caps, and trust-domain registration
- [x] Reopen-after-close fix: re-opened auctions now drop stale commits/reveals/results — mirrored in `Coordinator.Restore` replay — `TestReopenStartsFresh` + `reopen-after-close` fixture

## Federation discovery — done 2026-12-15

- [x] `peers` wire op: coordinator advertises its federation targets to authorized federated peers only (`PeersHandler` + `federation.PeerListHandler` gated on `Coordinator.IsPeer`) — `TestPeerDiscoveryOverMTLS`
- [x] `federation.PeerSet`: deduped, self-excluding, capped (256) outbound target set; `swarmnetd` merges gossiped targets each `-peer-interval` — discovered peers are outbound targets only, never implicit relay authorization (ADR 0005)
- [x] `-accept-peers` flag: inbound-only federated-peer authorization (relay/rep/peers) for coordinators this daemon should not dial

## Peer rotation + relay observability — done 2026-12-16

- [x] `Coordinator.GrantPeer`/`RevokePeer`: runtime mutation of the federated-peer allowlist, audit-logged as `peer-grant`/`peer-revoke` and replayed by `Restore` — the log is state-of-record over launch flags (ADR 0006)
- [x] Admin-gated bound sessions + `grant-peer`/`revoke-peer` wire ops + `Client` methods + `agent -op grant-peer -peer …` (daemon needs only `-admins`) — `TestPeerRotation`, `TestPeerRotationOverMTLS`
- [x] `Status().Federation`: authorized peers, per-peer admitted relay counts, rep-merge totals — counters replayed from the audit log (`TestFederationStatus`)

## Bilateral negotiation — done 2026-12-22

- [x] `a2a.Offer`/`a2a.Agreement`: signed, round-pinned offers (price + opaque terms) and terminal agreements
- [x] `pkg/auction/negotiation.go`: offer/counter-offer sessions between two registered agents — strict turn alternation (`ErrNotYourTurn`), party gating (`ErrNotParty`), forged-sig penalty (`ErrBadOfferSig`), `WithMaxNegRounds` expiry (default 32), reopen-after-terminal resets; all transitions audit-logged and replayed by `Restore` — `TestNegotiation*`
- [x] `neg-open`/`neg-offer`/`neg-accept`/`neg-decline`/`neg-settle` wire ops + `Client` methods + `agent -op neg-*` (`-neg`, `-counter`, `-round`, `-terms`) — `TestNegotiationOverMTLS`
- [x] Dual-attestation settlement: `agreed → settled` only after both parties attest; lone attestation = dispute evidence (ADR 0013)
- [x] Signed settlement attestations: `a2a.Attestation` verified against party card, portable third-party proof via `NegotiationInfo.Attestations`, signature in `neg-settle` audit payload (ADR 0014) — `TestNegotiationSettle` forged/misclaimed/replay coverage
- [x] Negotiation dispute: `neg-dispute` terminal contested state for `agreed` deals, reason in audit payload, attestation evidence preserved (ADR 0015) — `TestNegotiationDispute` + restore + fixture
- [x] Negotiation concurrency cap: `WithMaxOpenNegotiations` / `-max-neg` bounds live (open+agreed) sessions; live-duplicate `neg-open` rejected — `TestMaxOpenNegotiations`
- [x] Agent registration cap: `WithMaxAgents` / `-max-agents` bounds registered identities against register-flooding — `TestMaxAgents`
- [x] Agreed-session expiry: `-neg-ttl` deadline bounds the whole live session (open+agreed); `settle`/`dispute` touch-expire — `TestNegotiationTTL` extension
- [x] `Status().Negotiations` + console Negotiations panel; 4 `neg-*` evals v2 fixtures exercising accept, turn violations, decline/reopen, and the round cap (ADR 0007)

## Federated negotiation + lifecycle completion — done 2026-12-22

- [x] Pending responders: `neg-open` accepts a registered agent ID or a bare `spiffe://` responder; pending identity binds on the responder's first signed offer, capability enforced at bind (ADR 0008) — `TestPendingResponder`, `TestPendingResponderCapability`
- [x] `neg-relay` wire op + `BoundSession.RelayOffer` + `federation.RelayOffer`: peer coordinators inject responder (card, offer) pairs with the same trust-domain rule as bid relay; cards register on arrival, relays counted in `Status().Federation`, `neg-relay`/`neg-offer` replayed by `Restore` — `TestNegRelayOffer`, `TestFederatedNegRelayOverMTLS`
- [x] Auction `cancel`: opener/admin-gated retirement of open auctions without settlement (fixes no-bid auctions leaking the open cap); `cancel` audit event replayed; `Client.Cancel`, `agent -op cancel` (ADR 0009) — `TestCancelAuction`, `TestCancelFreesOpenCap`
- [x] 3 evals v2 fixtures: `cancel-empty-auction`, `neg-pending-responder`, `neg-open-unregistered-counterparty` — 19 v2 fixtures total

## Negotiation courier (responder-side federation) — done 2026-12-23

- [x] `neg-out` wire op: agent lodges a signed offer at its home coordinator for a remotely hosted negotiation — locally verified against the registered card (`BoundSession.OutboundOffer`), audit-logged as `neg-out`, forwarded by daemon `NegOutHandler` via `neg-relay` with `DialExpect` pinning (`TestOutboundOffer`)
- [x] `neg-pull` wire op: home coordinator proxies the host's `status` for one negotiation, returned only to identities in the negotiation's `peers` pair (`ErrNotParty` otherwise) — `NegotiationInfo.Peers` added to `Status()`
- [x] `PeerSet.AddrOf` host→addr resolution; `Client.OutboundOffer`/`PullNegotiation`; `agent -op neg-out|neg-pull -host spiffe://…`; daemon wiring reuses the existing peer set — no new flags (ADR 0008 follow-up) — `TestFederatedNegCourierOverMTLS` (responder never dials the host)

## Negotiation simulation — done 2026-12-23

- [x] `pkg/sim/negotiation_test.go`: 10 buyer/seller pairs negotiate with monotone-concession strategies (buyer walks to cap, seller to cost floor) — all agreements land inside ZOPA, no-overlap pairs decline, audit chain verifies (`TestNegotiationConvergence`)

## Negotiation TTL — done 2026-12-24

- [x] `WithNegTTL` coordinator default + per-`neg-open` TTL override (`request.TTL`, `Client.OpenNegotiationTTL`, `agent -op neg-open -neg-ttl`): absolute deadline in the `neg-open` audit payload (5-field, 4-field legacy decodes as never), touch-expire on ops, `SweepNegotiations` + `swarmnetd -neg-ttl` 30 s sweeper, `Deadline` on `NegotiationInfo`/console, `neg-expire` audit event replayed (ADR 0010) — `TestNegotiationTTL`, `neg-ttl-expired` fixture (20 v2 fixtures)

## Multi-party negotiation + fulfillment bridge — done 2026-12-29

- [x] `negotiation` generalized to n-party (`parties`/`agents` parallel slots): `neg-mopen` wire op + `agent -op neg-mopen -parties a,b` + `Client.OpenNegotiationMulti` — round-robin offers, unanimous-consent accept (counter-offer resets acceptances), all-party settle attestation, any-party decline/dispute; `WithMaxNegParties` (default 8) / `-max-neg-parties`; `a2a.Agreement.Parties` (ADR 0016) — `TestMultiParty*`
- [x] Pending-party slots: bare-SPIFFE counterparties bind agent identity + capability-check at first offer, per slot — `TestMultiPartyPendingBind`
- [x] `a2a.Fulfillment` + `neg-fulfill` op: signed deliverable anchor (SHA-256 digest + optional locator) on post-agreement states — evidence, not transition; verified against party card, replayed, surfaced via `Status().Negotiations[].Fulfillments` (ADR 0017) — `TestFulfillment`, `TestFulfillmentBadSig`
- [x] `NegotiationInfo.Peers` generalized to `[]string` + `Parties` (bound agents); console renders full party chain; `neg-pull` party-gates on the full set
- [x] Replay: `neg-mopen` + `neg-fulfill` restore deterministically — `TestMultiPartyRestore`, `TestMultiPartyFulfillOverMTLS`
- [x] 5 evals v2 fixtures: `neg-mopen-unanimous`, `neg-mopen-counter-reset`, `neg-mopen-pending-party`, `neg-fulfill-record`, `neg-mopen-party-cap` — 28 fixtures total
- [x] `neg-chain` op + `BoundSession.Chain` + `Client.ChainNegotiation` + `agent -op neg-chain`: party-gated execution auction bound to an `agreed`/`settled` deal — inherits capability, enforces the agreed price as a reveal-reserve ceiling (`ErrBidOverReserve`), caller = auction opener (ADR 0018) — `TestNegotiationChain`, `TestNegotiationChainDisputed`, `TestChainOverMTLS`
- [x] Chain link + reserve: `NegotiationInfo.Chained` ↔ `AuctionInfo.Negotiation`/`Reserve`; `neg-chain` audit event replays both; reopen severs the back-link — `TestNegotiationChainRestore`
- [x] 4 evals v2 fixtures: `neg-chain-execution`, `neg-chain-not-party`, `neg-chain-open-state`, `neg-chain-disputed` — 32 fixtures total

## Queued — needs decisions

- [x] Live LLM baseline executed against local Ollama `medgemma:4b` (OpenAI-compatible endpoint, temperature 0): laboratory tier — 53.6% cost savings vs live LLM, 100% vs 0% award accuracy, 100 tasks seed 42 → `benchmarks/results/latest-laboratory.json` (process-power M3). Frontier-model rerun still possible via `OPENAI_API_KEY`.
- [x] SPIRE/go-spiffe workload API integration for production SVID issuance + rotation (ADR 0012) — `pkg/transport.SPIRESource` wraps `workloadapi.X509Source` (live rotation per handshake); `-spire-socket` on `swarmnetd`/`agent`, SVID-derived identity, `NewServerTLS` config seam, `ClientTLSConfigFor` handshake-time peer authorization — `TestSPIRESourceBadSocket`, `TestNewServerTLSConfigInjection`; live smoke in `scripts/spire-smoke/run.sh` (spire-server/agent 1.16.1, unix:path attestation, full negotiate→settle loop over issued SVIDs)
