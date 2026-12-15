# ADR-0011: Interoperability strategy and feasibility gates

- **Date:** 2026-12-15
- **Origin:** brief ("validate official documentation, supported networks, deployments, assets and testnet availability before defining an integration as feasible"; explicit gates for CCTP and LayerZero)

## Status

Proposed. Each gate result is recorded in [integrations](../integrations/README.md); this ADR is updated, or superseded, when a gate is decided.

## Context

CCTP and LayerZero are different kinds of things: CCTP is a native-USDC burn-and-mint protocol with an attestation service; LayerZero is a generic messaging layer on which token transfers (OFTs) are built. Documentation mentioning an ecosystem is not evidence that a route works.

Verified on 2026-12-15 from official sources (details in the assessments): Circle lists Stellar as CCTP domain 27 with standard transfers only; the Stellar docs describe burn from Stellar with a testnet; LayerZero's metadata lists an EndpointV2 on Stellar testnet and mainnet. **Not verified:** any end-to-end testnet transfer, any particular OFT or pathway on Stellar testnet.

## Decision

1. Cross-chain is a **route** in `services/interoperability`, executed by a `BridgeAdapter` per protocol. The core does not know CCTP or LayerZero.
2. **No implementation issue is created for MPP, CCTP or LayerZero until the gate has passed.** Until then there are only research (gate) issues and one decision issue per integration; the decision issue lists the implementation breakdown that *will* be created on a pass, as text, not as issues. Stellar and x402 are different: official documentation already establishes support and they are core to the MVP, so they have a **spike first** and their implementation issues depend on the spike.
3. A gate passes only with **observable evidence** recorded in the repo: contract addresses read on the network, and a recorded testnet round trip (transaction hashes, times, tool versions). A documentation page is a lead, not evidence.
4. **CCTP gate:**
   - Official Circle listing of Stellar and the target EVM chain, with testnet (verified).
   - Testnet contract addresses for TokenMessengerMinter, the USDC SAC, and the destination contracts, confirmed by reading them on-chain.
   - A recorded testnet transfer end to end: Stellar burn (allowance then burn), attestation from Circle's sandbox attestation service, destination mint.
   - Handling of Stellar's 7-decimal versus CCTP's 6-decimal precision shown on a real transfer.
   - Behavior on delay and on failure of the attestation observed.
5. **LayerZero gate:**
   - Official endpoint deployment on Stellar testnet (verified) and on the chosen counterpart testnet.
   - An existing OFT (or OApp) for a test asset on both ends with a configured pathway (verifiers and executor) that can be used without deploying new contracts (not verified).
   - A recorded delivered testnet transfer visible in LayerZero Scan, and a programmatic fee quote.
   - If a new contract would have to be deployed by OrbitPay, the gate does **not** pass automatically: it needs the Soroban justification process.
6. **Sequence:** CCTP is evaluated first (closer to the MVP value: moving USDC). LayerZero is evaluated second and is Future unless its gate is clean.
7. Cross-chain MVP expectations: none required. M5 completes when the gates are **decided**, implementation optional.

## Alternatives considered

- **Treat both as implementable now.** Rejected: contradicts the brief and risks building on assumptions.
- **Use a third-party bridge aggregator.** Adds an opaque dependency in the trust path, against verifiable settlement. Rejected for now.
- **Skip cross-chain.** Wastes the Stellar CCTP availability. Kept as the fallback if both gates fail.

## Consequences

- Backlog: EPIC-05 (MPP), EPIC-08 (CCTP) and EPIC-09 (LayerZero) contain **only** gate research issues and a decision issue each. Implementation issues are created by that decision issue when, and only when, its gate passes. A failed gate cancels nothing because nothing was created.
- Honest scope: the demo does not depend on cross-chain.
- Gate evidence becomes part of the submission material.
