# ADR-0008: Protocol adapter design

- **Date:** 2026-12-15
- **Origin:** brief (independent adapters; do not assume x402 and MPP are equivalent); assessments of 2026-12-15

## Status

Proposed. The placement of buyer-side signing logic (SDK versus Go) is to be confirmed by a spike on the x402 Stellar flow (EPIC-04) and recorded as an amendment.

## Context

x402 and MPP both revive HTTP `402` but differ in who submits the transaction, whether a facilitator exists, the header scheme, and payment shapes (see [protocol adapters](../architecture/protocol-adapters.md)). Facts that constrain the design:

- Official Go x402 SDK: no Stellar mechanism. Official TypeScript has one.
- Stellar MPP SDK: TypeScript, no declared license.
- Buyer-side signing of Soroban authorization entries must run next to the key.

## Decision

1. Protocols are **adapters** behind a `ProtocolAdapter` port defined by the payment engine. Each adapter is a separate package and does not import another adapter.
2. Adapters normalize into a common `PaymentRequirement` that carries, as first-class fields, **who submits** and **who pays the fee**, because they change risk and verification.
3. Adapters treat demands and settlement responses as **untrusted**; settlement turns an adapter's observation into evidence by reading the chain.
4. **Buyer-side signing logic lives in the TypeScript SDK**, reusing the official x402 Stellar client scheme, so keys never reach the backend. The Go adapter validates, normalizes, and verifies.
5. MPP follows the **specification** (`draft-stellar-charge-00`), not copied SDK code, given the missing license. An MPP adapter is created only after its feasibility gate passes.
6. Every adapter passes a shared **conformance suite** and has recorded fixtures plus hostile-input tests.

## Alternatives considered

- **A single "402 adapter" for both protocols.** Hides real differences (facilitator, submitter, sessions). Rejected.
- **Reimplement x402 Stellar buyer logic in Go.** Gains one runtime but moves signing logic toward the server and duplicates a maintained client. Rejected for the MVP; revisit if a server-side signer ever exists.
- **A TypeScript sidecar service for protocols.** Isolated but adds a deployable. Kept as a fallback.
- **Vendor the TypeScript SDKs into the backend.** Not viable in Go.

## Consequences

- The SDK is security-sensitive and carries signing code; it depends on the official `@x402/stellar` package and inherits its limits (for example, an open upstream issue reports no support for payments from Soroban smart accounts).
- The backend can verify settlement without ever seeing a key.
- Adding a protocol means a new adapter plus conformance tests; core code does not change.
- x402 and MPP `session`-style flows need extra states and are out of the MVP.
