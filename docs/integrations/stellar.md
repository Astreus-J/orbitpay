# Stellar

Assessment date: 2026-12-15. **Verification level:** documentation and public repositories read on 2026-12-15; **a testnet run on 2026-12-17** ([Gate S evidence](evidence/gate-s-2026-12-17.md)) executed a payment and a Soroban transfer and read both back by hash.

## Official documentation

- Stellar developer docs: <https://developers.stellar.org/>
- Agentic payments (x402, MPP): <https://developers.stellar.org/docs/build/agentic-payments/x402/built-on-stellar>
- Go SDK (includes `clients/rpcclient` for Soroban RPC, `txnbuild`, `xdr`): <https://github.com/stellar/go-stellar-sdk> (Apache-2.0, v0.9.0 used). The earlier `github.com/stellar/go` is deprecated and archived.
- JavaScript SDK: <https://github.com/stellar/js-stellar-sdk> (Apache-2.0)

## Technical purpose in OrbitPay

The initial settlement network. OrbitPay prepares payments, has an external signer sign them, submits (or lets a facilitator submit), and verifies the result from the chain ([ADR-0010](../decisions/0010-stellar-integration-strategy.md)).

## Supported networks

Testnet and mainnet (pubnet). CAIP-2 identifiers used by x402: `stellar:testnet`, `stellar:pubnet`. OrbitPay accepts **testnet only**; the API refuses to start otherwise.

## Deployment availability (verified in documentation)

- USDC Stellar Asset Contract: testnet `CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA`, mainnet `CCW67TSZV3SSS2HXMBQ5JFGCKJNXKZM7UQUWUZPUTHXSTZLEO7SJMI75` (as published on the Stellar CCTP page; not independently read on-chain).
- Public testnet Soroban RPC: `https://soroban-testnet.stellar.org` (as used in official examples).

## Dependencies

`github.com/stellar/go-stellar-sdk` (Go), `@stellar/stellar-sdk` (TypeScript, used by the SDK and by x402/MPP client libraries), a testnet RPC endpoint, the testnet faucet for funding test accounts.

## Limitations and facts that shape the design

- Classic assets and Soroban contract tokens coexist; x402's Stellar scheme covers SEP-41 contract tokens only.
- Payers sign **authorization entries** in x402 and MPP pull mode; a facilitator or server is the transaction source.
- A Soroban transaction holds one `InvokeHostFunction` operation.
- USDC has 7 decimals on Stellar.
- Public RPC endpoints have no uptime guarantee; the demo needs retries and recorded evidence.
- Soroban RPC covered every read the spike needed (sequence, balances, contract entries, transactions); Horizon is not adopted. The public RPC keeps about 7 days of ledgers, so older transactions are `NOT_FOUND`.
- `simulateTransaction` accepts Soroban calls only; a classic payment cannot be simulated.
- Testnet USDC is a Stellar Asset Contract for `USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5`, 7 decimals (read from the ledger on 2026-12-17); an account needs a trustline before the contract answers a balance read.

## Security considerations

Non-custodial signing; verify by reading the transaction by hash and matching operation, destination, asset and amount; guard against a wrong or malicious RPC (single-RPC risk accepted for MVP, tracked as hardening); never log payloads containing auth entries together with credentials; testnet keys generated at run time only.

## Testability

High. Unit tests with a mock `ChainClient`; recorded fixtures; opt-in integration tests on testnet with run-time-generated accounts funded by the faucet. No real funds are ever involved.

## Implementation feasibility

**High, confirmed on testnet.** The Go `rpcclient` covers every call the payment path needs. Still unexercised: authorization-entry signing for a payer that is not the transaction source (E03-07), a USDC transfer, fee bumps and failure behavior under outage.

## MVP relevance

**Core.** Gate S passed on 2026-12-17.

## Sources

Stellar developer documentation pages above; `stellar/go` and `stellar/go-stellar-sdk` repository listings and licenses read through the GitHub API; the Go module proxy for the deprecation notice.
