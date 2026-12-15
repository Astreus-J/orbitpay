# Roadmap

The roadmap is organized in phases. Each phase is a GitHub milestone with an exit criterion. **There are no dates:** none were given, and inventing them would be noise. Order is driven by dependencies and by the goal of a working hackathon MVP first.

Execution status lives in GitHub (Issues, Milestones, Project). This file is the intent; GitHub is the truth.

## Phases and milestones

| # | Milestone | Epics | Exit criterion |
|---|---|---|---|
| 1 | **M1 — Foundation** | EPIC-01 | Repo, architecture, ADRs, CI, dev environment and backlog exist; a new contributor can run tests from the README. |
| 2 | **M2 — Core Payment Flow & Stellar** | EPIC-02, EPIC-03 | A payment intent can be created idempotently and a Stellar **testnet** payment can be executed with an external signer and its confirmation tracked. |
| 3 | **M3 — Protocol Integration** | EPIC-04, EPIC-05 | An agent can complete an x402 payment on Stellar testnet through OrbitPay. MPP gate is decided and, only if it passed, implemented. |
| 4 | **M4 — Policy Engine** | EPIC-06 | Payments are authorized by deterministic rules; `APPROVE`/`REVIEW`/`BLOCK` with explanations and audit history; negative tests prove limits are enforced. |
| 5 | **M5 — Interoperability** | EPIC-07, EPIC-08, EPIC-09 | CCTP and LayerZero feasibility gates are decided with evidence. Implement only what passed. |
| 6 | **M6 — Settlement & Verification** | EPIC-10, EPIC-13 | State machine in production use, evidence-backed receipts, independent confirmation verification; explorer only if justified. |
| 7 | **M7 — SDK & MCP** | EPIC-11, EPIC-12 | A developer can run an agent payment through the SDK and through MCP from the documented examples. |
| 8 | **M8 — Security & Submission** | EPIC-14, EPIC-15 | End-to-end test green, security review of the MVP done, demo environment and submission materials ready. |

The suggested ten milestones were consolidated to eight: "Stellar Integration" is inseparable from the core payment flow (a flow with no network is untestable), and "Security & Quality" and "Hackathon Submission" finish together. EPIC-14 (security and QA) is continuous: its issues are assigned to the phase where each control ships, and the final review closes in M8. Rationale: [ADR-0013](docs/decisions/0013-repository-and-workflow-conventions.md).

## Hackathon MVP versus the rest

```text
MVP        M1 ─ M2 ─ M3(x402) ─ M4 ─ M6(core) ─ M7 ─ M8
Post-MVP        M3(MPP, if gate) ─ M5(CCTP, if gate) ─ M6(explorer) ─ policy approvals UI
Future          LayerZero ─ mainnet ─ more networks/protocols ─ on-chain policy enforcement ─ external audit
```

M5 is on the MVP path only for the **gate decisions**. CCTP or LayerZero implementation enters the MVP only if a gate passes with a recorded testnet round trip and there is time; the product demo does not depend on it.

## Long-term direction

1. **Production readiness:** external security audit, mainnet enablement as an explicit, reviewed decision, operational runbooks, SLOs.
2. **Wider reach:** more networks and protocols as adapters, based on demand.
3. **Stronger enforcement:** move policy from advisory to signer-gated and, if justified, on-chain (see ADR-0007).
4. **Ecosystem:** public adapter interface, conformance test suite, third-party adapters.

## What changes this roadmap

- A feasibility gate failing (the integration is dropped or deferred; no implementation work existed to cancel for gated integrations).
- A security finding rated CRITICAL or HIGH (it goes before feature work).
- A decision change recorded as a new ADR.
