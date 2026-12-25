# ADR 0012 — SPIRE workload API for production SVIDs

## Status

Accepted

## Context

Every mTLS identity in the system — coordinator, federated peer, agent —
is a SPIFFE SVID, but the only issuance path was `DevCA`: an in-process
ed25519 CA with unrotated, unscoped keys, explicitly documented as dev-
only. The threat model queued production issuance and rotation as a
required-before-M4 gap. Approving the first non-stdlib dependency
unblocked it.

## Decision

`pkg/transport.SPIRESource` wraps `workloadapi.X509Source` from
`go-spiffe/v2` (v2.5.0, chosen to preserve the Go 1.23 floor — later
releases require newer toolchains) and produces `*tls.Config`s via
`spiffetls/tlsconfig`:

- `ServerTLSConfig` — `MTLSServerConfig` + `AuthorizeAny`, the SPIRE
  counterpart of `ServerConfig` (any client SVID rooted in the agent's
  bundles).
- `ClientTLSConfig` / `ClientTLSConfigFor` — the `ClientConfig`
  counterpart; `AuthorizeID` variants authorize a specific peer SVID at
  handshake time, and `DialExpect` still pins the URI SAN afterward.
- MinVersion forced to TLS 1.3 to match existing configs.

The source is live: SPIRE rotation updates SVID and bundles per
handshake with no restart, which is the property DevCA could never
provide. `swarmnetd -spire-socket` and `agent -spire-socket` swap the
whole cert path: no DevCA minting, no `ca.pem`, identities derived from
the issued SVID (an explicit `-spiffe` that disagrees is a startup
error). `NewServerTLS` admits a caller-built `*tls.Config` so the
server keeps a single serving path.

DevCA remains the default — the repo's zero-infrastructure contract for
tests, CI, and local smoke runs is unchanged.

## Consequences

- First external dependency: `go-spiffe/v2` + transitive grpc/protobuf/
  go-jose tree, confined to `pkg/transport/spire.go` and the two
  binaries' flag wiring. Deleting `spire.go` + the flags restores a
  stdlib-only tree.
- Automated coverage is adapter-level (`TestSPIRESourceBadSocket`,
  `TestNewServerTLSConfigInjection`): there is no in-process fake
  workload API in go-spiffe v2.5.0, so end-to-end SVID issuance is
  verified live: `scripts/spire-smoke/run.sh` stands up real
  spire-server + spire-agent 1.16.1 containers with `unix:path`
  workload attestation and runs the full negotiate→agree→settle loop
  over SPIRE-issued SVIDs (2026-12-25).

## Alternatives

- **Stay stdlib-only**: rejected — reimplementing the workload API
  (gRPC + protobuf + bundle semantics) duplicates exactly what SPIFFE
  is for.
- **spiffehelper or a vendored fake agent**: extra dep or test-only
  code path with no protocol coverage gain over DevCA for the parts we
  own (post-handshake URI-SAN checks already run on `*tls.Config`
  output).
- **Static cert file loading** (cert/key/chain PEMs): solves issuance
  but not rotation — the X509Source's live updates are the point.
