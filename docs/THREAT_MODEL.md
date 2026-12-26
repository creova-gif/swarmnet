# Threat Model — SwarmNet (STRIDE)

**Scope:** A2A capability discovery, Contract-Net sealed-bid task auctions,
Byzantine-resilient quorum consensus, mTLS/SPIFFE cross-org identity, and the
append-only audit log. Covers `pkg/` (core) and `ee/` (governance boundary).

## Trust Boundaries

- **TB1 — Agent → Coordinator:** external agents register CapabilityCards and
  submit TaskBids. All inputs untrusted; schema validation at the boundary.
- **TB2 — Coordinator ↔ Coordinator (cross-org):** federated clearing over
  mTLS/SPIFFE. Peer organizations are semi-trusted.
- **TB3 — Core → `ee/`:** enterprise governance code must never be required for
  core correctness; core tests pass with `ee/` deleted.
- **TB4 — Audit Log:** append-only, tamper-evident; consumers include buyers,
  regulators, CI gates.

## STRIDE Analysis

| Threat | Category | Surface | Mitigation | Test gate |
| :--- | :--- | :--- | :--- | :--- |
| Forged CapabilityCard / Sybil agent registration | Spoofing | TB1 | SPIFFE workload identity; signed cards; registry attestation | `TestRegisterRejectsBadCardAndSPIFFE` |
| Bid submitted under another agent's identity | Spoofing | TB1 | Bid signature bound to registered key + auction ID | `TestBidIdentityBinding`, `TestBoundSessionIdentity` |
| Auction coordinator misreports winning bid | Tampering | TB2 | Sealed-bid commit–reveal; outcome provable from log | `TestAuctionReconstruction` |
| Audit log mutation/reordering | Tampering | TB4 | Hash-chained append-only log; zero unlogged state mutations | `Log.Verify` (all tests) |
| Byzantine quorum equivocation (conflicting votes) | Tampering | TB2 | `n-f` quorum; equivocators lose all votes; evidence in log | `TestQuorumDetectsEquivocation` |
| Bid prices leaked before reveal | Info disclosure | TB1 | Commit–reveal; sealed commitment until close | `TestNoPrematureBidLeak` |
| PII/secrets in logs or CapabilityCard metadata | Info disclosure | TB1–TB4 | Schema-level field restrictions; redaction checks in CI | CI secret scan step |
| Agent repudiates losing bid / missed task | Repudiation | TB1 | Signed bids + signature-bearing audit trail | `TestNonRepudiation` |
| Auction flooding / capability-card spam | DoS | TB1 | Rate limits; reputation decay + floor | `TestThrottleLimits`, `TestPerIdentityRateLimit`, `TestReputationDecay` |
| Register-flooding with fresh SPIFFE identities exhausts memory | DoS | TB1 | `WithMaxAgents` / `-max-agents` caps registered agents — per-agent rate limits can't help (each new identity gets a fresh budget); re-registration is an update, not a new slot | `TestMaxAgents` |
| Malformed TaskBid crashes coordinator | DoS | TB1 | Strict schema validation; fuzzed decode path | `FuzzTaskBidDecode` |
| Core feature gated by `ee/` license check | Elevation | TB3 | `ee/` optional; license guard fails open for core | CI ee-removal step |
| Tenant data crosses boundary in federation | Elevation | TB2 | `WithTrustDomain` pins registration to one SPIFFE trust domain; signed reputation snapshots share worst-case scores cross-coordinator | `TestTenantIsolation`, `TestReputationSnapshotSharing` |
| Peer pushes reputation snapshot under another coordinator's identity | Spoofing | TB2 | `SnapshotHandler` binds `CoordinatorID` to the mTLS-authenticated peer + signature verifies | `TestSnapshotHandler` |
| Federation topology leaked to ordinary agents | Info disclosure | TB2 | `peers` op gated on the federated-peer allowlist (`PeerListHandler` → `Coordinator.IsPeer`) | `TestPeerDiscoveryOverMTLS` |
| Endpoint at an advertised address impersonates a peer coordinator | Spoofing | TB2 | `DialExpect` pins the dialed SVID URI SAN to the expected peer SPIFFE ID | `TestPeerDiscoveryOverMTLS` |
| Hostile peer inflates the discovered set into a dial storm | DoS | TB2 | `PeerSet` dedup + `MaxPeerSet` cap; discovered peers never gain inbound authorization | `TestPeerSetCap` |
| Non-admin identity rotates the federated-peer allowlist | Elevation | TB2 | `grant-peer`/`revoke-peer` bound to the `WithAdmins` allowlist (`ErrNotAdmin`); transitions audit-logged as `peer-grant`/`peer-revoke` | `TestPeerRotation`, `TestPeerRotationOverMTLS` |
| Non-party or out-of-turn identity injects/accepts a negotiation offer | Elevation | TB1 | `neg-*` ops bound to the two parties' mTLS identities; strict turn alternation (`ErrNotParty`, `ErrNotYourTurn`) | `TestNegotiationTurns`, `TestNegotiationOverMTLS` |
| Forged or renumbered negotiation offer | Tampering | TB1 | Offer signature covers coordinator-assigned round; verify against registered card (`ErrBadOfferSig` + reputation penalty) | `TestNegotiationBadSig`, `neg-turn-violations` fixture |
| Non-converging negotiation burns coordinator resources | DoS | TB1 | `WithMaxNegRounds` cap expires the session; offers count against the per-identity op rate limit | `TestNegotiationExpiry`, `neg-round-cap` fixture |
| `neg-open` spam grows coordinator memory unboundedly | DoS | TB1 | `WithMaxOpenNegotiations` / `-max-neg` caps live (open+agreed) sessions; live-duplicate `neg-open` rejected; terminal states free slots | `TestMaxOpenNegotiations` |
| Silent counterparty holds a negotiation slot forever | DoS | TB1 | `WithNegTTL` / `neg-open` TTL deadline bounds the whole live session (open **and** agreed) — touch-expire on ops + 30 s daemon sweeper; deadline is log-recorded so replay expires identically | `TestNegotiationTTL`, `neg-ttl-expired` fixture |
| Abandoned open auction permanently exhausts the open cap | DoS | TB1 | `WithAuctionTTL` / `open` TTL deadline — touch-expire on ops + shared 30 s sweeper; expiry drops bids and frees the slot, settled auctions are terminal | `TestAuctionTTL*`, `auction-ttl-expired` fixture |
| Peer injects a negotiation offer for an agent outside its trust domain | Spoofing | TB2 | `neg-relay` re-checks `trustDomainOf(card) == trustDomainOf(peer)`, card↔offer binding, and that the carried SPIFFE ID is the party on move | `TestNegRelayOffer`, `TestFederatedNegRelayOverMTLS` |
| Wrong agent hijacks a pending responder seat | Elevation | TB1 | `neg-open` pins `peers[1]` to the declared SPIFFE ID; the responder binds only via a card carrying that exact identity | `TestPendingResponder`, `neg-pending-responder` fixture |
| No-bid auctions permanently exhaust the open cap | DoS | TB1 | `cancel` retires open auctions without settlement — opener/admin gated, audit-logged (`ErrAuctionClosed` on settled) | `TestCancelAuction`, `cancel-empty-auction` fixture |
| Agent snoops a remote negotiation's standing price via home-coord proxy | Info disclosure | TB2 | `neg-pull` returns the `NegotiationInfo` only to session identities in the negotiation's `peers` pair (`ErrNotParty`); host resolved from `PeerSet` + `DialExpect` | `TestFederatedNegCourierOverMTLS` |
| Agent lodges a forged offer for remote forwarding | Tampering | TB1 | `neg-out` verifies the signature against the locally registered card before forwarding (`ErrBadOfferSig` + reputation penalty); host re-verifies at `neg-relay` | `TestOutboundOffer` |
| Party unilaterally claims an agreement executed | Repudiation | TB1 | `neg-settle` requires dual attestation — state flips only after BOTH parties attest; a lone attestation stays in `SettledBy` and the audit log as evidence | `TestNegotiationSettle`, `neg-settle` fixture |
| Host/coordinator fabricates an execution claim | Repudiation | TB1 | Optional signed `Attestation` (ed25519 over `negID|peer`, verified against the party's card like offers) is exposed in `status` — portable third-party proof; forged or misclaimed signatures are rejected `ErrBadAttestSig` + reputation penalty | `TestNegotiationSettle` forged/misclaimed cases |
| Burned party has no on-protocol recourse after a bad execution | Repudiation | TB1 | `neg-dispute` gives either party a terminal contested state — `DisputedBy`/`DisputeReason` recorded alongside surviving attestation evidence; no silent "agreed" limbo | `TestNegotiationDispute`, `TestNegotiationDisputeRestore`, `neg-dispute` fixture |
| Ops/console endpoints leak coordinator state | Info disclosure | ops | Read-only, unauthenticated by design — operator MUST bind to localhost or front with an auth proxy; no write ops exposed | `TestConsoleEndpoints` |

## Coverage Status

Implemented and verified:

- `Log.Verify` — audit hash-chain integrity (`pkg/audit`, exercised by sim test)
- Signed CapabilityCards and TaskBids (ed25519) — enforced in
  `Coordinator.Register` / `Coordinator.Reveal`
- SPIFFE ID format validation and uniqueness at registration —
  `a2a.ValidSPIFFE`, tested by `TestRegisterRejectsBadCardAndSPIFFE`
- Commit–reveal integrity — `ErrCommitMismatch` on forged reveals
- Auction lifecycle gates — closed auctions reject commits/reveals, duplicate
  commits/reveals rejected, capability matching enforced; covered by
  `TestLifecycleGates` / `TestCapabilityGate`
- Lifecycle ownership — wire-opened auctions may only be settled by the
  identity that opened them (or an authorized admin via `WithAdmins`), so a
  participant cannot force premature settlement of others' auctions;
  covered by `TestSessionLifecycleBinding`
- Throttling — per-auction bidder cap, concurrent-open-auction cap, and
  per-identity sliding-window op rate limit (`WithMaxBidsPerAuction` /
  `WithMaxOpenAuctions` / `WithRateLimit`), covered by `TestThrottleLimits`
  and `TestPerIdentityRateLimit`
- Reputation decay — protocol violations (bad signature, commitment
  mismatch) decay an agent's trust score; the score scales its effective
  rate limit and a floor rejects chronic offenders (`WithReputation`,
  `WithReputationRecovery`), covered by `TestReputationDecay` and
  `TestReputationRecovery`
- Transport-identity binding — `BoundSession` pins every operation to the
  transport-authenticated SPIFFE ID; cross-identity register/commit/reveal
  rejected, covered by `TestBoundSessionIdentity`
- mTLS SVID attestation — `pkg/transport` extracts the SPIFFE ID from the
  verified client certificate's URI SAN after the TLS 1.3 handshake and
  produces the `BoundSession`; covered by `TestMTLSSessionBinding` and
  `TestNoSVIDRejected` (in-process CA, no external deps)
- Wire protocol — `transport.Server` serves the full auction flow
  (register/open/commit/reveal/close) as NDJSON over mTLS; end-to-end
  covered by `TestAuctionOverMTLS` including a rejected cross-identity
  reveal on the wire
- Byzantine quorum equivocation detection — `consensus.Verify`, exercised by
  `TestSwarmAccuracyUnderFaults` (20 agents, 30% faulty) and
  `TestQuorumDetectsEquivocation`
- Tenant isolation — `WithTrustDomain` restricts registration to a single
  SPIFFE trust domain; covered by `TestTenantIsolation`
- Cross-coordinator reputation sharing — signed `federation.Snapshot`
  exports merge with min semantics (worst observed wins; no trust
  laundering); covered by `TestReputationSnapshotSharing`. Wire pushes are
  bound to the mTLS peer identity (`SnapshotHandler`); a lying peer can
  deflate but never inflate scores — accepted per the semi-trusted-peer
  model (ADR 0004)
- Crash recovery — `Coordinator.Restore` rebuilds registry, auction,
  result, and reputation state purely from the verified audit chain;
  covered by `TestStatusRestore`
- Ops/console surface — `-ops` (`/healthz`, `/status`) and `-console`
  (dashboard + `/api/*`) expose read-only coordinator state with no
  authentication; intended for localhost/operator-network binding only
- Deterministic outcomes — AgentID tie-break, covered by
  `TestDeterministicTieBreak` and `evals/fixtures/v1`
- Peer discovery — `peers` op serves outbound targets to authorized
  federated peers only; discovered coordinators become outbound targets
  and never inherit inbound relay authorization (ADR 0005); covered by
  `TestPeerDiscoveryOverMTLS`, `TestPeerSet`, `TestPeerSetCap`, and
  `TestPeerListHandler`
- Auction reopen semantics — a re-opened auction drops the prior round's
  commits, reveals, and results (live path and audit replay agree);
  covered by `TestReopenStartsFresh` and `evals/fixtures/v2`
- Peer rotation — `grant-peer`/`revoke-peer` wire ops mutate the
  federated-peer allowlist at runtime, restricted to `WithAdmins`
  identities and audit-logged for replay (ADR 0006); covered by
  `TestPeerRotation` and `TestPeerRotationOverMTLS`
- Relay observability — `Status().Federation` reports authorized peers,
  per-peer admitted relay counts, and reputation merges ingested;
  counters replay from the audit log (`TestFederationStatus`)
- Auction cancel — `cancel` retires open auctions without settlement
  (opener/admin gated, audit-replayed); settled auctions are terminal
  (`ErrAuctionClosed`); covered by `TestCancelAuction`,
  `TestCancelFreesOpenCap`, and `cancel-empty-auction`
- Federated negotiation — pending responders opened toward a bare SPIFFE
  ID bind on first offer; `neg-relay` admits peer-carried (card, offer)
  pairs under the same trust-domain rule as bid relay (ADR 0008);
  covered by `TestPendingResponder`, `TestNegRelayOffer`, and
  `TestFederatedNegRelayOverMTLS`
- Negotiation courier — `neg-out` forwards locally verified signed
  offers to remote hosts (`DialExpect`-pinned peer resolution);
  `neg-pull` proxies remote state back to negotiation parties only;
  covered by `TestOutboundOffer` and `TestFederatedNegCourierOverMTLS`
- Bilateral negotiation — signed offer/counter-offer sessions between two
  registered agents with enforced turn alternation, terminal
  agree/decline/expire states, and audit-replay reconstruction (ADR 0007);
  covered by `TestNegotiation*`, `TestNegotiationOverMTLS`, and the
  `neg-*` evals v2 fixtures

Queued (tracked in `TASKS.md`, required before M4):

- SPIRE workload API integration — shipped in ADR 0012:
  `swarmnetd`/`agent -spire-socket` source SVIDs from a SPIRE agent via
  `workloadapi.X509Source` with live rotation (transports keep the same
  URI-SAN session binding). Honest-gate remainder: no in-process fake
  workload API in go-spiffe v2.5.0 — verified live via
  `scripts/spire-smoke/run.sh` (server+agent 1.16.1 in Docker,
  unix:path attestation, negotiate→settle over issued SVIDs)

## Residual Risk & Gates

- Critical/High mitigations MUST be covered by automated tests before any moat
  gate above M1 is claimed (`moat_register.yaml`, brand-trust acceptance
  threshold).
- Independent security review required before M4 commercial launch.
- Revisit this document with every architectural change (per `SECURITY.md`).
