# Operating swarmnetd

## Quick start (dev CA)

```sh
swarmnetd -addr :9462 -console :9090 -audit audit.log \
          -ca-out ca.pem -ca-key-out ca.key   # first run: mint CA
swarmnetd -addr :9462 -console :9090 -audit audit.log \
          -ca ca.pem -ca-key ca.key           # restarts
```

Agents need the same `ca.pem` and their own SVID-signed identity via
`agent -ca ca.pem -key agent.key ...`.

## SPIRE (production identity)

```sh
swarmnetd -spire-socket /tmp/spire-agent/public/api.sock \
          -trust-domain example.org -spiffe spiffe://example.org/coord
```
SVIDs come from the workload API; no CA flags. Verified by
`scripts/spire-smoke.sh` (ADR 0012).

## Flag reference (resource map)

| flag | bounds | default |
|---|---|---|
| `-max-agents` | registered identities (cards/spiffes/rep/opLog) | unlimited |
| `-max-open` | live auctions | unlimited |
| `-max-bids` | bids per auction | 256 |
| `-max-neg` | live negotiations (open+agreed) | unlimited |
| `-auction-ttl` | auction deadline | none |
| `-neg-ttl` | negotiation deadline (whole live session) | none |
| `-rate-ops` | per-agent ops/min | unlimited |
| `-peers`/`-accept-peers` | authorized federation peers | none |
| `-peer-interval` | gossip period | off |
| `-admins` | admin SPIFFE allowlist (grant/revoke-peer) | none |
| `-audit` | audit log path | memory only |
| `-ops` | ops listener | `-addr` |

Production posture: always set `-audit` + the `-max-*` caps + TTLs.
Terminal records (closed auctions, settled/disputed negotiations) are
the durable ledger and grow by design — size disk accordingly.

## Federation topology

Each domain lists peers with `-peers spiffe://t2/coord,...` and (for
static discovery) `-accept-peers`. Gossip merges peer sets over
`peers` ops. Reputation flows via `rep` snapshots; bids via `relay`;
negotiations via `neg-out` → `neg-pull`/`neg-relay` courier flow.

## Console

`-console :9090` serves a read-only ops dashboard: `/` HTML,
`/api/status`, `/api/audit?n=N`. It has **no auth** — bind to loopback
or front with a proxy. Auto-refresh 2s.

## Observability

`status` op returns the full `auction.Status` snapshot (agents,
auctions, negotiations, federation counters). The console renders it.
There is no metrics exporter — the audit log + status op are the
telemetry substrate.
