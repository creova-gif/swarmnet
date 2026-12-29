# ADR 0017: Fulfillment records — the fulfillment bridge

## Status
Accepted — 2026-12-29

## Context
Settlement attestations (ADR 0014) prove a party claims it executed —
but they carry no link to the delivered work. The ledger can say "both
sides attested" without saying *what* was delivered, so disputes and
third-party verification stall at the protocol boundary. The deferred
"fulfillment bridge" is that link: anchoring a verifiable reference to
actual work product into the same audit trail.

## Decision
`a2a.Fulfillment` — a signed record binding a negotiation, the
fulfilling party, a SHA-256 deliverable digest, and an optional
locator — attaches to any post-agreement negotiation
(`agreed | settled | disputed`).

```go
type Fulfillment struct {
    NegotiationID string
    Peer          string   // fulfilling party's SPIFFE ID
    Hash          [32]byte // deliverable content digest
    URI           string   // optional locator; empty allowed
    Signature     []byte   // ed25519 over negID|peer|hash|uri
}
```

- **`neg-fulfill` wire op + audit event**: any party to the negotiation
  submits the record; the signature verifies against the party's
  registered card — same binding as offers and attestations. Providers
  anchor deliverables; buyers can anchor payment or acceptance receipts.
- **Evidence, not transition**: fulfillment attaches proof without
  changing state — post-agreement states admit records precisely because
  `disputed` deals need evidence most. The audit log stays append-only;
  repeated fulfillment by one party appends successive records
  (deliverable v1, v2, …).
- **Replay**: `neg-fulfill` payloads
  (`id|peer|hash-hex|uri-hex|sig-hex`) reattach records on `Restore`;
  `NegotiationInfo.Fulfillments` surfaces them via `status`/`neg-pull`.

## Consequences
- The ledger chain now runs offer → agreement → attestation → *proof of
  work*: a verifier can check the deliverable hash offline against the
  fulfilling party's card — the protocol's evidence extends past the
  coordinator.
- Deliberately not payment rails or escrow: the record is a commitment
  to a deliverable, not a transfer. Financial settlement semantics stay
  in opaque `terms` / off-protocol.

## Alternatives considered
- **Folding the hash into `neg-settle`**: overloads attestation and
  forces delivery-before-attest; separate records allow deliver →
  counterparty verifies → attest ordering.
- **Restricting fulfillment to the responder**: buyers legitimately
  anchor receipts too; any-party submission keeps the evidence surface
  symmetric.
