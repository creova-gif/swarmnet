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

### Negotiations (bilateral, signed offers)
State: `open → agreed → settled|disputed`; `open → declined|expired`.
| op | fields | effect |
|---|---|---|
| `neg-open` | `neg`, `offer` | open w/ signed offer (dup-gated, `-max-neg` cap) |
| `neg-offer` | `neg`, `offer` | counter-offer; ed25519 sig over `negID|price|nonce` |
| `neg-accept` | `neg` | party-accept standing offer → `agreed` + `Agreement` |
| `neg-decline` | `neg` | terminal decline |
| `neg-settle` | `neg`, `attestation` | signed execution attestation → `settled` when both attest |
| `neg-dispute` | `neg`, `reason` | terminal contestation; reason hex-encoded in audit payload |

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
