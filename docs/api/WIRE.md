# Wire Protocol Reference

swarmnet clients speak a single-request NDJSON protocol to `swarmnetd`
over mTLS. One `request` object per connection; the server replies with
one `reply` object. `agent -op <op>` is the reference CLI; programmatic
clients use `pkg/transport.Client`.

## Envelope

Request (`pkg/transport/server.go`):

```json
{"op":"<op>","card":{...},"auction":"...","agent":"...","capability":"...",
 "commit":"<base64>","bid":{...},"snap":{...},"peer":"<spiffe>",
 "neg":"<neg-id>","offer":{...},"attestation":{...},"reason":"...",
 "negentry":{...},"host":"<spiffe>","ttl":0}
```

Reply:

```json
{"ok":true,"error":"","result":{...},"peer":"","status":{...},
 "peers":[...],"agreement":{...},"neginfo":{...}}
```

`error` strings are stable wire contracts — evals fixtures assert them
(e.g. `not a negotiation party`, `negotiation not open`, `duplicate
registration`). `neg-*` ops authenticate the *caller*; `attestation` is
verified against the **attesting party's** registered card key.

## Ops

### Identity
| op | fields | effect |
|---|---|---|
| `register` | `card` | register/replace capability card (gated by `-max-agents`, dup-gated) |
| `grant-peer` | `peer` | add coordinator SPIFFE to authorized peer set (admin SPIFFE only) |
| `revoke-peer` | `peer` | remove peer |

### Auctions (sealed-bid Vickrey)
| op | fields | effect |
|---|---|---|
| `open` | `auction`, `capability` | open auction (dup-gated on live ID) |
| `commit` | `auction`, `commit` | base64 commitment `H(bid‖nonce)` |
| `reveal` | `auction`, `bid` | reveal; verifies commitment, quorum-settles |
| `cancel` | `auction` | opener-gated cancel (live only) |
| `close` | `auction` | force close reveal phase |

### Negotiations (2–9 parties, signed offers — ADR 0016)
State: `open → agreed → settled|disputed`; `open → declined|expired`.
Offers are turn-gated round-robin through the party list; any non-author
party may `neg-accept` the standing offer — `agreed` forms on unanimous
consent; a counter-offer resets acceptances.
| op | fields | effect |
|---|---|---|
| `neg-open` | `neg`, `agent`, `capability`? | bilateral open (dup-gated, `-max-neg` cap) |
| `neg-mopen` | `neg`, `parties[]`, `capability`? | multi-party open; responders = agent or bare-SPIFFE IDs (`-max-neg-parties` cap) |
| `neg-offer` | `neg`, `offer` | counter-offer; ed25519 sig over `negID|round|agent|price|terms` |
| `neg-accept` | `neg` | consent to standing offer → `agreed` + `Agreement` when unanimous |
| `neg-decline` | `neg` | terminal decline |
| `neg-settle` | `neg`, `attestation` | signed execution attestation → `settled` when all parties attest |
| `neg-dispute` | `neg`, `reason` | terminal contestation; reason hex-encoded in audit payload |
| `neg-fulfill` | `neg`, `fulfillment` | signed deliverable anchor `negID|peer|hash|uri` — evidence on post-agreement states (ADR 0017) |
| `neg-chain` | `neg`, `auction` | open an execution auction bound to the agreement — inherits its capability, enforces the agreed price as a reveal-reserve ceiling (`ErrBidOverReserve`); caller becomes auction opener; `agreed`/`settled` only (ADR 0018) |

### Federation (peer coordinators only)
| op | fields | effect |
|---|---|---|
| `relay` | `auction`,`commit`/`bid` | relay bid across trust domain |
| `rep` | `snap` | reputation snapshot merge |
| `peers` | — | list coordinator's peer set (for gossip merge) |
| `neg-out` | `neg`,`offer`,`host` | ship offer bundle to foreign coordinator |
| `neg-pull` | `neg` | pull a `neg-out` bundle (responder-side) |
| `neg-relay` | `negentry` | host-applied inbound offer round |

### Introspection
| op | fields | effect |
|---|---|---|
| `status` | — | full `auction.Status` snapshot (also drives console) |

## Audit binding

Every mutation appends a `pipe` audit event (`seq|type|payload` → hash
chain). Payloads are canonical `|`-joined strings; free text (dispute
reason) is hex-encoded so replay is unambiguous. `Restore` replays the
log to rebuild state and re-verifies signatures — the log is the source
of truth, memory is a projection.

## Console (optional, `-console :port`)

Read-only HTTP: `/` dashboard, `/api/status`, `/api/audit?n=N`.
Loopback-oriented; no auth — bind accordingly.
