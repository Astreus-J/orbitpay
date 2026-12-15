# Core domain model

Status: **Proposed**. Field lists are the intended shape, not a schema; the schema is created by the issues in EPIC-02.

## Entities

```text
Agent ──owns──▶ Account ref (address + network; no keys)
  │
  ├──has──▶ Policy ──versions──▶ PolicyVersion ──contains──▶ Rule
  │
  └──requests──▶ PaymentIntent ──has──▶ PolicyDecision ──may need──▶ ApprovalRequest
                      │
                      ├──has──▶ ExecutionAttempt (tx on a network)
                      ├──has──▶ RoutePlan ──▶ Leg(s)           (cross-chain only)
                      ├──has──▶ Evidence(s)
                      └──ends in──▶ Receipt
AuditEvent  (append-only; every state change and every decision)
```

| Entity | Purpose and key fields |
|---|---|
| **Agent** | The caller identity: `agent_id`, owner/organization, scoped API credentials (stored hashed), status. An agent never carries keys. |
| **Account ref** | A payer or payee: `network` (CAIP-2, for example `stellar:testnet`), `address`, optional label. OrbitPay stores addresses only. |
| **Money** | `asset` (network + asset id), `amount` as an integer in the asset's smallest unit, `decimals`. Never floating point. Mind per-chain precision: Stellar USDC has 7 decimals, CCTP messages use 6. |
| **PaymentIntent** | Root of the lifecycle. `id`, `idempotency_key`, `agent_id`, `payer`, `payee`, `amount`, `source` and `destination` (network, asset), `protocol_context` (direct, x402 requirement, MPP challenge), `state`, `route_kind`, `expires_at`, timestamps. |
| **Policy / PolicyVersion / Rule** | Immutable versions. A rule has a type (`max_amount`, `period_limit`, `network_allow`, `asset_allow`, `recipient_allow`, `requires_approval`, ...), parameters and an effect. Editing creates a new version. |
| **PolicyDecision** | Result of evaluating one intent: `decision` (`APPROVE` / `REVIEW` / `BLOCK`), ordered `reasons` (rule id, outcome, explanation), `policy_version`, `input_digest`, `evaluated_at`. Immutable. |
| **ApprovalRequest** | Created by `REVIEW`. Status, approver identity, decision time. Approval moves the intent to `AUTHORIZED`; it does not rewrite the original decision. |
| **ExecutionAttempt** | One submission of a transaction: network, tx hash, submitted-at, observed status. An intent may have more than one attempt (retry after a definite failure), never two live ones. |
| **RoutePlan / Leg** | For cross-chain: ordered legs (for example Stellar burn, attestation, destination mint) each with its adapter and normalized status. |
| **Evidence** | Observed fact: `kind` (`stellar_tx_result`, `cctp_attestation`, ...), source reference, content digest, `observed_at`, verifier version. Evidence is what lets a state advance. |
| **Receipt** | Final record for a `VERIFIED` payment: intent, decision, evidence digests, final state; a digest and, once designed, a signature. |
| **AuditEvent** | Append-only record of who/what changed what and why. Hash-chained so tampering is detectable ([ADR-0009](../decisions/0009-settlement-verification-model.md)). |

## Invariants

1. A `PaymentIntent` has exactly one state at a time and the state changes only through the [lifecycle](payment-lifecycle.md) transition table.
2. An intent is executed at most once. Idempotency keys are unique per agent; execution takes a per-intent lock.
3. Amounts are integers; conversions between precisions are explicit, tested, and refuse to silently drop value.
4. A `PolicyDecision` is immutable and reproducible: the same `(policy_version, input)` yields the same decision.
5. `VERIFIED` implies at least one `Evidence` of the source-chain confirmation (and of destination settlement for cross-chain).
6. No entity stores private keys, seeds or signing material of users.

## Open questions

- Whether `REVIEW` is a state of the intent or only a status of its decision/approval (this document and ADR-0006 assume the latter, to keep the lifecycle minimal).
- Receipt signing key custody and format (ADR-0009).
- Multi-tenant ownership beyond a single organization (Future).
