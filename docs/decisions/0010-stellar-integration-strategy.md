# ADR-0010: Stellar integration strategy

- **Date:** 2026-12-15
- **Origin:** brief (Stellar is the initial priority ecosystem; Stellar SDK; Soroban only when justified)

## Status

Proposed. Confirmed when the Stellar testnet spike (EPIC-03) executes and reads back a payment through the chosen client, and the gate in [integrations](../integrations/README.md) is recorded as passed.

## Context

Verified from official documentation on 2026-12-15 ([assessments](../integrations/stellar.md)): Stellar exposes classic assets and Soroban token contracts; USDC exists as a SAC on testnet and mainnet; x402 and MPP both have official Stellar support; CCTP and LayerZero have Stellar deployments with testnet environments. The Stellar project maintains a Go SDK with an RPC client.

Not yet verified by execution: a payment through OrbitPay's chosen client on testnet.

## Decision

1. **Network scope:** Stellar **testnet only** for the foundation and MVP. The process refuses other networks at start-up. Mainnet enablement is a separate security-reviewed decision.
2. **Client:** use `github.com/stellar/go` (`rpcclient` for Soroban RPC) inside `adapters/stellar`, behind the `ChainClient` port. Whether Horizon is also needed for classic account reads is decided in the spike; the preference is to minimize surfaces.
3. **Assets:** start with native XLM and testnet USDC through its SAC (SEP-41 interface). Other assets arrive as configuration plus tests.
4. **Signing:** external, via the `Signer` port, supporting transaction signatures and Soroban authorization-entry signatures ([ADR-0005](0005-non-custodial-architecture.md)).
5. **No custom Soroban contracts** at MVP ([Soroban assessment](../integrations/soroban.md) lists the conditions for changing that).
6. **Verification reads** go through a separate read path from submission so a second RPC can be added without touching submission.
7. **Fee sponsorship** is a property of the flow (x402 facilitator, MPP server). OrbitPay does not run a sponsor in the MVP.

## Alternatives considered

- **JavaScript Stellar SDK in a sidecar.** Best coverage, adds a runtime. Not needed for the backend's read/verify role.
- **Horizon-centric integration.** Rejected as the default for Soroban flows pending the spike; kept for classic reads if needed. Its long-term status relative to RPC is to be checked in the spike.
- **Run our own RPC node.** Operational burden for no MVP value; use public testnet RPC.
- **Mainnet from the start.** Contradicts testnet-first safety and the hackathon scope.

## Consequences

- One chain client port keeps other networks possible.
- Public testnet RPC reliability affects demos; retries and recorded evidence mitigate it.
- A single RPC for verification is an accepted MVP risk (threat T-07).
