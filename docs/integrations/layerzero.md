# LayerZero

Assessment date: 2026-12-15. **Verification level:** official documentation and official deployment metadata read; **no message or transfer was sent**; no OFT was found or tested.

## Official documentation

- LayerZero V2 on Stellar (Soroban contracts): <https://docs.layerzero.network/v2/developers/stellar/overview>
- Deployed endpoints and libraries: <https://docs.layerzero.network/v2/deployments/deployed-contracts>
- Deployment metadata API (machine-readable): <https://metadata.layerzero-api.com/v1/metadata/deployments>
- Message tracking: LayerZero Scan (linked from the Stellar overview).
- Repository (license not asserted by GitHub; mixed, read each package): <https://github.com/LayerZero-Labs/LayerZero-v2>

## Technical purpose in OrbitPay

LayerZero is a **messaging layer**. Value moves only if an **OFT** (Omnichain Fungible Token) or a custom OApp exists for the asset on both ends with a configured pathway. OrbitPay would quote, initiate and track such transfers through a `BridgeAdapter`. Unlike CCTP there is no generic "send USDC with LayerZero" without a token contract that implements it.

## What was verified in official sources

| Fact | Source |
|---|---|
| LayerZero extends V2 to Stellar via Soroban; developers can build OApps and OFTs connecting Stellar to LayerZero-supported chains; Soroban contracts are Rust compiled to WASM with Soroban-specific adaptations for authorization, storage and token handling | Stellar overview |
| Documented guides for building an OApp and an OFT, configuring the security stack (DVNs), executor and execution options on Stellar | Stellar overview navigation |
| **Stellar testnet**: EndpointV2 `CALTBA5S6GRJEHAXFP45LGGLKWWAF7HTZCPNUBUJF2HWWRRLQNV35AIV`, **EID 40600**, with `sendUln302`, `receiveUln302`, `executor`, price feed, treasury and fee libraries listed | Metadata API |
| **Stellar mainnet**: EndpointV2 `CCQLLRE5JBAWYCW3KTWOIWLMFDUOKROQVZNSALQMGOSXNW3ERUOWTZGK`, **EID 30600** | Metadata API |
| For Stellar **mainnet** the metadata lists many verifier networks (DVNs, for example LayerZero Labs, Paxos, Deutsche Telekom, Ondo, and others) | DVN metadata |

## What was **not** verified

- Any existing **OFT or OApp on Stellar testnet** with a configured pathway to an EVM testnet. The experimental OFT list endpoint returned an empty result for `stellar-testnet`; that endpoint is experimental, so this is a hint, not proof of absence.
- **DVN availability on Stellar testnet.** The DVN metadata endpoint contains only mainnet chain keys (no testnet keys at all), so testnet verifier availability cannot be read from it.
- Executor behavior, fee quoting and delivery on the testnet pathway.
- Third-party claims (for example USDT0 live on Stellar mainnet since September 2026 in a community repository) were **not confirmed from an official source** and are not relied on.

## Dependencies

An OFT/OApp per asset and pathway; DVN(s) and executor for that pathway; testnet XLM and gas on both chains; LayerZero Scan for tracking; the Stellar contracts and SDK packages named in the docs.

## Limitations

- Token movement depends on the existence and configuration of an OFT; OrbitPay cannot create liquidity or a token.
- Security of a route is the security of its configured verifiers; the choice of DVNs is a trust decision that must be visible to the user.
- If a pathway requires deploying a contract, that is a **custom contract**, which triggers the justification process ([Soroban assessment](soroban.md), C-2).
- Delivery and execution can occur in a single destination transaction, which the state machine accommodates by allowing `MESSAGE_DELIVERED` to be skipped.

## Security considerations

Verifier (DVN) and executor configuration, peer-address spoofing, message replay across pathways, wrong-asset OFT, fee manipulation, and unreviewed community OFTs. A route must name its verifier set in the evidence. No unaudited contract should receive value.

## Testability

Low–Medium until an OFT pathway is found. Unit tests with recorded packets; the real transfer is opt-in and gate evidence.

## Implementation feasibility

**Low–Medium.** Endpoint availability is confirmed; a usable testnet token pathway is not. **Gate L is not passed.**

## MVP relevance

**Future.** M5 decides the gate; no MVP dependency.

## Sources

The official pages and the metadata API above, read on 2026-12-15 (the raw metadata response is not stored in the repository).
