# Payment lifecycle

Status: the transition table is **implemented and tested** in [`services/payment-engine/lifecycle`](../../services/payment-engine/lifecycle/state.go). Semantics around it are **Proposed** ([ADR-0009](../decisions/0009-settlement-verification-model.md)).

## Principle

> Submitted is not settled.

A payment advances only when evidence for that step exists. Handing a transaction to a network proves nothing about whether it was included, finalized, delivered or credited.

## States

| State | Meaning | Evidence that justifies entering it |
|---|---|---|
| `REQUESTED` | The intent exists. | The accepted API request. |
| `AUTHORIZED` | Policy returned `APPROVE`, or a human approved a `REVIEW`. | A `PolicyDecision` (and, for review, an approval record). |
| `SUBMITTED` | A signed transaction was handed to a network. **Not settlement.** | The submit response and transaction hash. |
| `SOURCE_CHAIN_CONFIRMED` | The source chain finalized the transaction successfully. | A ledger/transaction result read back from the chain, matching the intent (payee, amount, asset). |
| `MESSAGE_DELIVERED` | The cross-chain message or attestation reached the destination side. | Protocol evidence (an attestation, a delivered packet). |
| `DESTINATION_CHAIN_SETTLED` | The destination chain finalized the credit to the recipient. | A destination transaction result read back from that chain. |
| `VERIFIED` | OrbitPay independently re-checked the evidence and issued a receipt. | The settlement verifier's checks all passed. |
| `FAILED` | Terminal failure, with `failure_stage`, `reason`, and `funds_at_risk`. | The failure observation. |

## Transitions

```text
single chain:
  REQUESTED → AUTHORIZED → SUBMITTED → SOURCE_CHAIN_CONFIRMED → VERIFIED

cross chain:
  REQUESTED → AUTHORIZED → SUBMITTED → SOURCE_CHAIN_CONFIRMED
            → MESSAGE_DELIVERED → DESTINATION_CHAIN_SETTLED → VERIFIED
  (MESSAGE_DELIVERED may be skipped when the protocol delivers and settles in one
   destination transaction; the verifier still records both pieces of evidence)

any non-terminal state → FAILED
VERIFIED and FAILED are terminal
```

Rejected by the code and covered by tests: skipping authorization, `SUBMITTED → VERIFIED`, `SOURCE_CHAIN_CONFIRMED → VERIFIED` on a cross-chain route, any move backwards, any move out of a terminal state. A property test checks that no path reaches `VERIFIED` without passing `SOURCE_CHAIN_CONFIRMED` (and `DESTINATION_CHAIN_SETTLED` when cross-chain).

## Who moves the state

| Transition | Decided by | Never decided by |
|---|---|---|
| → `AUTHORIZED` | payment-engine, from a policy decision or an approval | an adapter, the client |
| → `SUBMITTED` | payment-engine after a successful adapter submit | the client's say-so |
| → `SOURCE_CHAIN_CONFIRMED`, `MESSAGE_DELIVERED`, `DESTINATION_CHAIN_SETTLED` | settlement, from evidence | an adapter's unverified claim |
| → `VERIFIED` | settlement verifier only | any other module |
| → `FAILED` | any module, with a reason | — |

## Chain notes

- **Stellar.** A submit returns an acknowledgement, not a result. The final result is read back by transaction hash. Stellar ledgers close on a short cadence and a closed ledger is final, so `SOURCE_CHAIN_CONFIRMED` is a read of a finalized, successful result rather than a number of confirmations. The verifier must also match the result to the intent (operation, destination, asset, amount); a successful but different transaction is not a confirmation.
- **CCTP (if its gate passes).** A burn from Stellar attests at the finalized threshold (2000). `MESSAGE_DELIVERED` corresponds to an attestation being available; `DESTINATION_CHAIN_SETTLED` to the mint on the destination.
- **LayerZero (if its gate passes).** Delivery and execution (`lzReceive`) can happen in one destination transaction, which is why `MESSAGE_DELIVERED` is skippable.

## Failure handling

`FAILED` is terminal, but a failure after value has left the source is not the same as a failure before:

| `failure_stage` | `funds_at_risk` | Meaning |
|---|---|---|
| before `SUBMITTED` | no | Nothing was sent. Safe to retry as a new attempt or intent. |
| `SUBMITTED` (never confirmed, expired) | no, once expiry is proven | The transaction can no longer land. Needs proof (expiry ledger/time bound passed), not a timeout guess. |
| after `SOURCE_CHAIN_CONFIRMED` on a cross-chain route | **yes** | Value left the source and did not arrive. Needs recovery. |

Recovery of a stuck cross-chain payment is modeled as a **new, linked recovery intent** (for example completing a CCTP mint with the existing attestation), not as moving a terminal state backwards. This keeps the audit trail honest. This is an open design point in ADR-0009.

## Idempotency, retries, timeouts

- Create and execute calls carry an `Idempotency-Key`; replays return the original result.
- Re-submitting a transaction after an ambiguous failure (timeout, unknown status) first **reads by hash**; it never builds a second payment while the first might still land.
- Every state has an expiry; reaching it is a `FAILED` with a recorded reason, never a silent stall.
- Cross-chain timeouts are per leg and configurable by route.
