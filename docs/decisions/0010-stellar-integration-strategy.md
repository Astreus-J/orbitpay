# ADR-0010: Stellar integration strategy

- **Date:** 2026-12-15
- **Origin:** brief (Stellar is the initial priority ecosystem; Stellar SDK; Soroban only when justified)

## Status

Accepted, amended 2026-12-17. Gate S passed: a testnet payment was prepared, signed, submitted and read back by hash through the Go SDK's RPC client ([evidence](../integrations/evidence/gate-s-2026-12-17.md)). The amendment names the maintained SDK module (point 2) and settles the Horizon question; nothing else in the decision changed.

## Context

Verified from official documentation on 2026-12-15 ([assessments](../integrations/stellar.md)): Stellar exposes classic assets and Soroban token contracts; USDC exists as a SAC on testnet and mainnet; x402 and MPP both have official Stellar support; CCTP and LayerZero have Stellar deployments with testnet environments. The Stellar project maintains a Go SDK with an RPC client.

Not yet verified by execution: a payment through OrbitPay's chosen client on testnet.

## Decision

1. **Network scope:** Stellar **testnet only** for the foundation and MVP. The process refuses other networks at start-up. Mainnet enablement is a separate security-reviewed decision.
2. **Client:** use `github.com/stellar/go-stellar-sdk` (`protocols/rpc` for the RPC shapes, `txnbuild`, `xdr`, `strkey`, `network`) inside `adapters/stellar`, with a small JSON-RPC client of the adapter's own over `net/http` in place of the SDK's `clients/rpcclient` (amended in E03-05: the SDK's client does not honour a call's context on the wire, and one hung call blocks every later call on it, which is what `Submit` must not suffer while it reads a hash), behind the `ChainClient` port. The module this ADR first named, `github.com/stellar/go`, is deprecated and archived (its module file points to `go-stellar-sdk`); the replacement is Apache-2.0 and still a 0.x release, so pin it and read its changelog on every update. **Horizon is not adopted:** the spike read balances, sequences, contract entries and transactions through the RPC alone. Its one gap is history: the public RPC keeps about 7 days of ledgers, so verifying an older transaction needs another source, to be added behind the same read path (point 6) if a need appears. The adapter imports only the SDK packages it uses; the SDK's dependency tree is large and never reaches `services/`.
3. **Assets:** start with native XLM and testnet USDC through its SAC (SEP-41 interface). Other assets arrive as configuration plus tests.
4. **Signing:** external, via the `Signer` port, supporting transaction signatures and Soroban authorization-entry signatures ([ADR-0005](0005-non-custodial-architecture.md)).
5. **No custom Soroban contracts** at MVP ([Soroban assessment](../integrations/soroban.md) lists the conditions for changing that).
6. **Verification reads** go through a separate read path from submission so a second RPC can be added without touching submission.
7. **Fee sponsorship** is a property of the flow (x402 facilitator, MPP server). OrbitPay does not run a sponsor in the MVP.

## Alternatives considered

- **JavaScript Stellar SDK in a sidecar.** Best coverage, adds a runtime. Not needed for the backend's read/verify role.
- **Horizon-centric integration.** Not adopted. The spike read sequences, balances, contract entries and transactions through the RPC alone, and simulation is an RPC method. It remains a candidate only as a second source for transactions older than the RPC's retention (about 7 days), behind the same read path.
- **Run our own RPC node.** Operational burden for no MVP value; use public testnet RPC.
- **Mainnet from the start.** Contradicts testnet-first safety and the hackathon scope.

## Consequences

- `simulateTransaction` rejects classic operations. A classic payment cannot be simulated; a Soroban call (including a transfer through the native asset's or USDC's contract) can, and returns the resource fee and authorization entries. E03-03 sends XLM through the native asset's contract (`transfer` on the native Stellar Asset Contract), the same call as for USDC, so that one path is simulated, checked and signed for both; the cost is that a payment carries no memo.
- Re-submitting an already confirmed transaction answers `TRY_AGAIN_LATER`, and an unknown or expired hash answers `NOT_FOUND` without an error: `ChainClient` implementations look the hash up before treating a submit answer as final.
- One chain client port keeps other networks possible.
- Public testnet RPC reliability affects demos; retries and recorded evidence mitigate it.
- A single RPC for verification is an accepted MVP risk (threat T-07).
