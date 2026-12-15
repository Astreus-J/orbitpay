# ADR-0006: Payment intent model

- **Date:** 2026-12-15
- **Origin:** derived from the brief's lifecycle requirements; not yet validated by an implementation

## Status

Proposed. Confirmed or changed by the EPIC-02 spike that implements the first intent end to end (Stellar testnet payment).

## Context

OrbitPay must treat a payment as a thing with identity, history and a lifecycle, independent of which protocol requested it or which chain settles it. Agents retry, networks are ambiguous, and protocols differ (x402 demands, MPP challenges, direct payments).

## Decision

Model every payment as a **PaymentIntent**, the root aggregate:

- Created from a request (direct, or normalized from a protocol demand), keyed by an agent-scoped **idempotency key**.
- Immutable core terms: payer, payee, amount (integer, asset, decimals), source and destination network/asset, protocol context, expiry. Changing terms means a new intent.
- A single `state` governed by the [lifecycle](../architecture/payment-lifecycle.md) transition table (implemented in `services/payment-engine/lifecycle`).
- Related records, not embedded state: policy decision(s), approval, execution attempts, route legs, evidence, receipt, audit events ([domain model](../architecture/domain-model.md)).
- **`REVIEW` is a decision/approval status, not a lifecycle state.** The intent stays `REQUESTED` until authorized, keeping the state machine at the eight required states.
- At most one live execution attempt; a retry after a *definite* failure is a new attempt, after an *ambiguous* one it first reads by hash.

## Alternatives considered

- **Payment as a bare transaction record.** Cannot represent authorization, approval or cross-chain legs. Rejected.
- **Separate aggregates per protocol (x402 payment, MPP payment).** Duplicates policy and settlement. Rejected; protocol specifics live in `protocol_context` and adapters.
- **`REVIEW` as an explicit state (`PENDING_APPROVAL`).** Clearer in a list view, but extends the state set the brief defines. Kept as an open alternative if the approval UX needs it.
- **Mutable intents (edit amount).** Breaks the guarantee that the policy decision applies to what is paid. Rejected.

## Consequences

- Policy, execution and verification all reference one durable id.
- The API exposes intents and their sub-resources; protocol-specific endpoints are adapters on top.
- Approval handling needs its own table and status, not a state-machine edge.
- If `PENDING_APPROVAL` is added later it must be a new ADR superseding this one and a change to the lifecycle package and tests.
