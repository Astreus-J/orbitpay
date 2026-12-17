# Integration assessments

Initial technical assessment of every external technology OrbitPay depends on or plans to support.

**Read this first.** Everything here was established by reading official documentation and public metadata on **2026-12-15**. **No transaction was executed on any testnet** while writing this, and no key was created. So the word *verified* below means "confirmed in an official source", never "works end to end". A feasibility gate passes only with a recorded testnet run ([ADR-0011](../decisions/0011-interoperability-strategy.md)).

## Summary

| Integration | Official support found | Testnet | Gate | Feasibility | MVP relevance |
|---|---|---|---|---|---|
| [Stellar](stellar.md) | Yes (SDKs incl. Go RPC client) | Yes | Gate S: execute and read back a testnet payment (**passed**) | **High** | **Core, MVP** |
| [Soroban](soroban.md) | Yes | Yes | n/a (no custom contract planned) | **High** as a target; custom contract **not justified** | Target only; no contracts in MVP |
| [x402](x402.md) | Yes: official Stellar `exact` scheme (v2), hosted facilitator with testnet | Yes | Gate X: facilitator `/supported` lists `stellar:testnet` and a payment round trip | **High** for the buyer flow | **MVP** |
| [MPP](mpp.md) | Yes: official Stellar docs, draft spec, TypeScript SDK | Yes (SDK defaults to testnet) | Gate M: spec stable enough, Go validation feasible from the spec, testnet round trip | **Medium**: TypeScript-only SDK without a license | Post-MVP unless gate passes early |
| [Circle CCTP](cctp.md) | Yes: Circle lists Stellar (domain 27) | Yes (sandbox attestation API, testnet contracts) | Gate C (see below) | **Medium–High** for Stellar → EVM USDC | Post-MVP; gate decision in M5 |
| [LayerZero](layerzero.md) | Yes: official Soroban contracts and docs; EndpointV2 on Stellar testnet and mainnet | Endpoint yes; OFT and pathway **unverified** | Gate L (see below) | **Low–Medium**: needs an OFT per asset | Future; gate decision in M5 |

## Feasibility gates

A gate is a checklist of observable facts. There are two kinds. **Gated integrations (MPP, CCTP, LayerZero):** no implementation issue exists until the gate passes; the backlog holds only the gate research and a decision issue that lists, as text, the breakdown to create on a pass. **Spike-confirmed integrations (Stellar, x402):** official documentation already establishes support and they are core to the MVP, so the backlog has a spike (gates S and X) and implementation issues that depend on it; if a spike overturns the approach, those issues are revised or cancelled.

| Gate | Check | Status on 2026-12-15 |
|---|---|---|
| **S — Stellar** | Testnet account funded by the testnet faucet; a payment submitted through `adapters/stellar` is read back by hash and matched to the intent | **Passed 2026-12-17** through the SDK directly ([evidence](evidence/gate-s-2026-12-17.md)); the adapter itself arrives with E03-03 |
| **X — x402** | Public testnet facilitator `/supported` (with a testnet API key) lists `stellar:testnet` + `exact`; a round trip pays a test resource and its transaction is read back from the chain | Documentation verified; not run |
| **M — MPP** | Spec reviewed as stable enough to implement; challenge/credential validation feasible in Go from the specification (SDK has no license); a charge round trip on testnet against the official demo or a local server | Documentation verified; not run |
| **C — CCTP** | Stellar and the target EVM chain listed by Circle with testnet (✅ verified); testnet contract addresses read on-chain; recorded testnet burn on Stellar → sandbox attestation → mint on EVM testnet; 7↔6 decimal handling seen on a real transfer; attestation delay/failure behavior observed | Listing verified; rest not run |
| **L — LayerZero** | EndpointV2 on Stellar testnet (✅ verified in official metadata); an existing OFT/OApp pathway between Stellar testnet and an EVM testnet usable without new contracts, verifiers available for the pathway; delivered transfer visible in LayerZero Scan; programmatic fee quote | Endpoint verified; OFT, verifiers, delivery **not verified** |

## Evidence conventions

Gate evidence goes in `docs/integrations/evidence/<gate>-<date>.md`: tool versions, addresses, transaction hashes, timings, and what failed. Never include keys, seeds or API tokens. Testnet transaction hashes and contract addresses are public and welcome.

## Sources used on 2026-12-15

Each assessment lists its own sources. Third-party articles and community repositories were treated as **leads to check**, not as evidence; where they disagreed with official sources, the official source won and the disagreement is noted (for example a community repository claiming USDT0 on Stellar mainnet since September 2026, which was not confirmed from an official source and is not relied on).
