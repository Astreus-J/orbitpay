# Circle CCTP (Cross-Chain Transfer Protocol)

Assessment date: 2026-12-15. **Verification level:** Circle and Stellar documentation read in full for the Stellar parts; **no burn, attestation or mint was executed**; no contract was read on-chain.

## Official documentation

- Circle: supported blockchains and domains: <https://developers.circle.com/cctp/concepts/supported-chains-and-domains>
- Stellar: cross-chain USDC transfers with CCTP: <https://developers.stellar.org/docs/tokens/cross-chain-transfers>
- Circle's own "CCTP on Stellar" guide, contract list and `CctpForwarder` guide (linked from both pages above) must be re-read when the gate is executed.

## Technical purpose in OrbitPay

Move **native USDC** between Stellar and other CCTP chains without wrapped assets: burn on the source, obtain Circle's attestation, mint on the destination. OrbitPay would orchestrate and verify; the user's signer burns.

## What was verified in official documentation

| Fact | Source |
|---|---|
| Stellar is a supported CCTP blockchain, **domain 27** | Circle table and domain list |
| Stellar supports **Standard Transfer** as source; **Fast Transfer is N/A** (standard attestation is already fast); upfront fees ❌; Forwarding Service ❌ for Stellar as a destination | Circle table |
| For inbound transfers to Stellar, use the **`CctpForwarder`** contract so funds reach the right recipient | Circle table note |
| A burn from Stellar attests at the **finalized threshold (2000)**, even when 1000 is requested | Stellar page |
| Burn flow: `deposit_for_burn` (or `..._with_hook`) on `TokenMessengerMinter`; fetch message and attestation from `GET /v2/messages/27?transactionHash=<hash>`; call `receiveMessage` on the destination `MessageTransmitterV2` | Stellar page |
| `TokenMessengerMinter` **pulls** USDC with `transfer_from`, so the caller must `approve` first: two Soroban invocations and two signatures by default; a wrapper contract or a larger one-time allowance reduces this | Stellar page |
| Stellar USDC has **7 decimals**; CCTP messages use **6**; only the first 6 decimals are burned and the 7th stays in the account | Stellar page |
| Destination mint options: self-mint, a third-party relayer (`destination_caller` restricts it), or Circle's **Forwarding Service** via a hook (not usable if `destination_caller` is set) | Stellar page |
| Testnet: "if a mainnet is listed, its official testnet is also supported" | Circle page |
| Testnet addresses published by Stellar: `TokenMessengerMinter` `CDNG7HXAPBWICI2E3AUBP3YZWZELJLYSB6F5CC7WLDTLTHVM74SLRTHP`; USDC SAC `CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA`; sandbox attestation API `https://iris-api-sandbox.circle.com`; RPC `https://soroban-testnet.stellar.org` | Stellar page examples (not independently read on-chain) |

## Supported networks

Many EVM and non-EVM chains (Circle's page lists, among others, Arbitrum, Base, Ethereum, Avalanche, Solana, Sui, Aptos, Starknet and Stellar). Secondary articles quote a number of connected chains and a go-live date for Stellar; those were **not** relied on, the Circle table is.

## Dependencies

USDC and a funded testnet account on both ends; Circle's sandbox attestation service (a third party); a destination-chain wallet that can submit `receiveMessage` (or the Forwarding Service, which has a fee); the `CctpForwarder` for inbound routes.

## Limitations

- Standard transfer only from Stellar; no Fast Transfer.
- Two transactions on the Stellar side unless a wrapper is used (the published wrapper is a **testnet-only demo**; audit before any production use).
- USDC only for Stellar. Precision differences must be visible to users.
- Dependence on Circle's attestation service availability (a failure leaves value burned and unminted: threat T-11).

## Security considerations

The burn is irreversible: authorization must be exact (amount, destination domain, recipient bytes). Recipient encoding differs per chain (32-byte padding, Solana token accounts). Verify the message and attestation match the intent before minting; a stuck transfer after burn is `funds_at_risk` and needs the recovery-intent model. Allowances to `TokenMessengerMinter` should be bounded and short-lived. Never log attestations together with credentials.

## Testability

Medium. Circle publishes a sandbox attestation service and testnets; a full run needs testnet USDC (faucet) on Stellar and an EVM testnet. Unit tests use recorded attestation fixtures; the real round trip is opt-in and its result is the gate evidence.

## Implementation feasibility

**Medium–High** for **Stellar → EVM**. Documentation, testnet contracts and an example flow exist. **Gate C is not passed** until a recorded testnet round trip exists.

## MVP relevance

**Post-MVP.** M5 decides the gate; implementation enters the MVP only if the gate passes with time to spare. The demo must not depend on it.

## Sources

The two pages above (read on 2026-12-15).
