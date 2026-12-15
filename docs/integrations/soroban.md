# Soroban

Assessment date: 2026-12-15. **Verification level:** documentation read; nothing deployed or executed.

## Official documentation

- Soroban smart contracts on Stellar: <https://developers.stellar.org/> (section "Build Smart Contracts")
- Rust SDK: <https://github.com/stellar/rs-soroban-sdk> (Apache-2.0)
- Token interface: SEP-41 (Soroban token standard), referenced by the x402 Stellar scheme.
- Stellar CCTP page, which shows a Soroban wrapper-contract pattern: <https://developers.stellar.org/docs/tokens/cross-chain-transfers>

## Technical purpose in OrbitPay

Soroban is the smart-contract layer OrbitPay **interacts with**: SEP-41 token transfers, SACs for classic assets, protocol contracts (CCTP, LayerZero endpoint, MPP's one-way-channel contract). It is **not** a place where OrbitPay deploys its own contracts at MVP.

## Supported networks and availability

Testnet and mainnet. Contracts OrbitPay depends on exist already (USDC SAC, CCTP contracts, LayerZero EndpointV2, the MPP channel contract); see their assessments.

## Dependencies

Rust and the Stellar CLI would be needed **only** if a custom contract were ever built. For interaction: the Go and JavaScript SDKs.

## Limitations

- One host-function operation per transaction.
- Authorization is explicit (auth entries), which is powerful (policy-aware accounts) and subtle (expiration, binding).
- Contract code is public and immutable unless designed otherwise; bugs cost real money on mainnet.

## Security considerations

Contracts require independent audit before any value is at risk. Teaching tests are not an audit. Any deployed contract adds an upgrade/admin-key question that conflicts with the non-custodial stance unless designed away.

## Testability

Local and testnet execution for contracts if built; interaction is testable with mocks and testnet.

## Is a custom contract justified? (decision record)

**Not for the MVP.** Everything the MVP needs exists on-chain already and is used through SDKs. A contract is justified only when one of these is concretely required, and each needs an ADR and a threat-model update first:

| Candidate | Why it could justify a contract | Status |
|---|---|---|
| **C-1: policy-enforcing smart account** (enforcement level C in [ADR-0007](../decisions/0007-policy-engine-design.md)) | Limits enforced at authorization time even if the agent holds a key. The only way to make spending limits non-bypassable. | Future. Needs wallet support and an audit. |
| **C-2: OFT or wrapper for a LayerZero route** | If gate L finds no existing OFT, OrbitPay would need to deploy one to demonstrate a route. | Only if gate L is otherwise clean; likely Future. |
| **C-3: one-signature wrapper for CCTP** (approve + burn in one invocation) | Reduces two signatures to one. The Stellar docs already publish a testnet-only demo wrapper. | Prefer reusing the pattern; do not deploy unaudited wrappers to mainnet. |
| **C-4: on-chain receipt anchoring** | Public timestamp for receipts. | Not needed: transaction hashes are already on-chain evidence. |

## Implementation feasibility and MVP relevance

Interaction: high, MVP. Custom contracts: not justified; `contracts/soroban/` is intentionally not created.
