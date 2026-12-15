# Stellar

Assessment date: 2026-12-15. **Verification level:** documentation and public repositories read; no testnet run.

## Official documentation

- Stellar developer docs: <https://developers.stellar.org/>
- Agentic payments (x402, MPP): <https://developers.stellar.org/docs/build/agentic-payments/x402/built-on-stellar>
- Go SDK (includes `rpcclient` for Soroban RPC, `horizonclient`, `stellartoml`): <https://github.com/stellar/go> (Apache-2.0)
- JavaScript SDK: <https://github.com/stellar/js-stellar-sdk> (Apache-2.0)

## Technical purpose in OrbitPay

The initial settlement network. OrbitPay prepares payments, has an external signer sign them, submits (or lets a facilitator submit), and verifies the result from the chain ([ADR-0010](../decisions/0010-stellar-integration-strategy.md)).

## Supported networks

Testnet and mainnet (pubnet). CAIP-2 identifiers used by x402: `stellar:testnet`, `stellar:pubnet`. OrbitPay accepts **testnet only**; the API refuses to start otherwise.

## Deployment availability (verified in documentation)

- USDC Stellar Asset Contract: testnet `CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA`, mainnet `CCW67TSZV3SSS2HXMBQ5JFGCKJNXKZM7UQUWUZPUTHXSTZLEO7SJMI75` (as published on the Stellar CCTP page; not independently read on-chain).
- Public testnet Soroban RPC: `https://soroban-testnet.stellar.org` (as used in official examples).

## Dependencies

`github.com/stellar/go` (Go), `@stellar/stellar-sdk` (TypeScript, used by the SDK and by x402/MPP client libraries), a testnet RPC endpoint, the testnet faucet for funding test accounts.

## Limitations and facts that shape the design

- Classic assets and Soroban contract tokens coexist; x402's Stellar scheme covers SEP-41 contract tokens only.
- Payers sign **authorization entries** in x402 and MPP pull mode; a facilitator or server is the transaction source.
- A Soroban transaction holds one `InvokeHostFunction` operation.
- USDC has 7 decimals on Stellar.
- Public RPC endpoints have no uptime guarantee; the demo needs retries and recorded evidence.
- Soroban RPC and Horizon have different roles; which is needed for which read is settled in the spike (not assumed here).

## Security considerations

Non-custodial signing; verify by reading the transaction by hash and matching operation, destination, asset and amount; guard against a wrong or malicious RPC (single-RPC risk accepted for MVP, tracked as hardening); never log payloads containing auth entries together with credentials; testnet keys generated at run time only.

## Testability

High. Unit tests with a mock `ChainClient`; recorded fixtures; opt-in integration tests on testnet with run-time-generated accounts funded by the faucet. No real funds are ever involved.

## Implementation feasibility

**High.** Mature SDKs, public testnet, official agentic-payment support. Open point: confirm the Go `rpcclient` covers every call the verifier needs (spike in EPIC-03).

## MVP relevance

**Core.** Gate S is the first thing to pass after the foundation.

## Sources

Stellar developer documentation pages above; `stellar/go` repository listing and license read through the GitHub API.
