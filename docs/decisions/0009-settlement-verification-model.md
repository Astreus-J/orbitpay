# ADR-0009: Settlement verification model

- **Date:** 2026-12-15
- **Origin:** brief ("do not mark a transaction as settled merely because it was submitted"; required states); implemented transition table

## Status

Proposed. The transition table is implemented and tested. Receipt signing, audit chaining details and recovery semantics are open and listed below.

## Context

Submission, inclusion, finality, cross-chain delivery and destination credit are different facts. Agents and merchants rely on "paid" meaning paid. Protocol participants (facilitators, servers, bridges) report success; those reports are claims.

## Decision

1. Payment states: `REQUESTED`, `AUTHORIZED`, `SUBMITTED`, `SOURCE_CHAIN_CONFIRMED`, `MESSAGE_DELIVERED`, `DESTINATION_CHAIN_SETTLED`, `VERIFIED`, `FAILED`. Transitions per route are defined in [payment lifecycle](../architecture/payment-lifecycle.md) and implemented in `services/payment-engine/lifecycle`. Single-chain payments skip the message and destination states.
2. **Only the settlement verifier may move a payment to `VERIFIED`**, and only after re-reading chain state itself and matching it to the intent (operation, destination, asset, amount).
3. **Evidence-first:** every post-`SUBMITTED` state records an `Evidence` item (raw result digest, source, time, verifier version).
4. **Receipts** are produced at `VERIFIED`: intent terms, decision reference, evidence digests, final state, and a content digest. The chain transaction is the primary cryptographic evidence; the receipt adds a tamper-evident summary.
5. **Audit events** are append-only and hash-chained; a verifier detects alteration or deletion.
6. `FAILED` is terminal and records `failure_stage`, `reason` and `funds_at_risk`. Recovery of a stuck cross-chain transfer is a **new linked recovery intent**, never a backwards transition.
7. Timeouts end in `FAILED` with proof where required (for example that a transaction can no longer land), not on a guess.

## Alternatives considered

- **Trust the adapter or facilitator success flag.** Simple, and exactly the failure mode the brief forbids. Rejected.
- **Confirmation counting.** Not how Stellar finality works; the state is a read of a finalized result, not a depth.
- **Allow `FAILED → previous` for recovery.** Rewrites history and weakens auditability. Rejected.
- **Signed receipts only (no chain evidence).** A receipt without chain evidence is an assertion. Rejected as sole proof.

## Consequences

- Verification needs reliable chain reads; single-RPC dependence is a known weakness (hardening task).
- A receipt signing key, if adopted, is an OrbitPay attestation key that holds no funds; its custody, rotation and format need a separate decision before use. Without it, receipts are digests only.
- The state machine is small enough to test exhaustively, which is the point.

## Open items

- Receipt signature scheme and key custody.
- Exact evidence schemas per chain and protocol.
- Whether `PENDING_APPROVAL` should become a state (see ADR-0006).
- Recovery intent semantics for CCTP and LayerZero once gates pass.
