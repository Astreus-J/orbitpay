# OrbitPay — Project Definition

## Product

**OrbitPay — Financial Infrastructure for Autonomous Agents.**

An open-source, API-first, modular financial infrastructure layer that lets AI agents and applications discover payment capabilities, authorize transactions, execute payments across supported networks, and verify settlement.

Stellar is the initial priority ecosystem. The architecture supports more networks and payment protocols through independent adapters.

## Vision

Make blockchain payment infrastructure accessible, interoperable, secure and verifiable for autonomous agents and applications.

## Objectives

1. **Let an agent pay safely.** A developer gives an agent a spending policy; the agent pays within it, and OrbitPay refuses or escalates everything else.
2. **Make settlement provable.** Every payment ends in either a verified receipt backed by chain evidence, or an explicit failure with a reason.
3. **Hide protocol and network differences.** x402, MPP and future protocols map into one internal payment model; cross-network movement is a route, not a bespoke integration.
4. **Be a foundation others can build on.** Stable `/v1` API, OpenAPI contract, TypeScript SDK, MCP server, documented extension points.
5. **Ship a focused hackathon MVP without compromising the architecture.** The MVP is a thin, real slice of the design, not a throwaway.

## Principles

| Principle | What it means in practice |
|---|---|
| API-first | The OpenAPI contract leads; SDK and MCP are clients of it. |
| Open source | Apache-2.0. Decisions are recorded in public ADRs. |
| Modular architecture | Modular monolith, small module interfaces, adapters at every external edge. |
| Non-custodial by default | OrbitPay never holds user funds or user private keys. Signing stays with the user or an explicitly authorized wallet. |
| Deterministic financial authorization | The Policy Engine is a pure, versioned, reproducible evaluator. Same input and policy, same decision, always. |
| Verifiable settlement | Payment states are explicit; `VERIFIED` requires evidence. Submitted is not settled. |
| Protocol interoperability | Protocols are adapters; they are not assumed equivalent. |
| Developer-first | Small API surface, typed SDK, clear errors (RFC 9457), runnable examples. |
| Security by design | Threat model first, negative tests for every control, testnet and mocks until audited. |
| Extensible across networks | Adding a network means writing an adapter, not changing the core. |

## Security stance

- OrbitPay is **not a custodian**. It must never be able to move user funds on its own.
- The **Policy Engine decides whether OrbitPay will help with a payment; it is not a wallet control.** Cryptographic wallet security remains the hard boundary. How a policy decision can *gate signing* is an explicit design question with three enforcement levels, documented in [ADR-0007](docs/decisions/0007-policy-engine-design.md) and the [security architecture](docs/security/security-architecture.md).
- **No model-made financial decisions.** Models may propose a payment; whether it is authorized is decided by deterministic rules that are auditable and reproducible.

## Scope

### MVP (hackathon)

Must demonstrate the core product end to end, on **testnet only**:

- Payment intent API with idempotency.
- Stellar testnet payment execution and confirmation tracking (non-custodial: external signer).
- x402 buyer flow on Stellar testnet.
- Policy Engine with the core rules (max amount, periodic limit, network/asset allowlist, recipient allowlist, agent scoping) and `APPROVE` / `REVIEW` / `BLOCK` with explanations.
- Explicit payment state machine and verified receipts for Stellar payments.
- TypeScript SDK and MCP server over the above.
- Feasibility gates for MPP, CCTP and LayerZero **evaluated and documented**, with implementation only for gates that pass.
- End-to-end test, security review of the MVP, demo, submission material.

### Post-MVP

MPP adapter (if its gate passes and the value is clear), CCTP route Stellar → EVM testnet (if its gate passes), human approval workflow UI, explorer, richer policy rules, receipt signing hardening, additional observability.

### Future

LayerZero route (gated), mainnet enablement, additional networks and protocols, on-chain policy enforcement through a Soroban smart account (only if justified), external security audit, multi-tenant operation.

The classification of every backlog item is in [docs/planning/backlog.md](docs/planning/backlog.md).

## Non-goals

- Custody, key management for end users, or a hosted wallet.
- A new bridge or token. OrbitPay orchestrates existing protocols (CCTP, LayerZero); it does not implement one.
- An exchange, swap router or trading venue.
- Autonomous financial decision-making by AI models.
- Mainnet operation, real funds, or production deployment during the foundation and hackathon phases.
- Smart contracts without a concrete justification (see [Soroban assessment](docs/integrations/soroban.md)).
- Claiming support for an integration because its documentation mentions the ecosystem. Support means a passed feasibility gate and a recorded testnet run.

## Glossary

| Term | Meaning |
|---|---|
| Payment intent | OrbitPay's record of "this agent wants to pay this recipient this amount", the root of the payment lifecycle. |
| Policy | A versioned set of deterministic rules attached to an agent or account. |
| Decision | The Policy Engine output: `APPROVE`, `REVIEW` or `BLOCK`, with reasons. |
| Adapter | An isolated implementation of a port for one network or protocol. |
| Route | The sequence of legs that moves value from a source network/asset to a destination. |
| Evidence | Observed, verifiable facts about a payment (a ledger result, an attestation). |
| Feasibility gate | Observable conditions an integration must meet before implementation work starts. |
| KZ | The Kazemiya development agent methodology (v0.5.0) used to organize work. See [workflow](docs/development/workflow.md). |
