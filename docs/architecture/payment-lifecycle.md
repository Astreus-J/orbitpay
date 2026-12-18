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

## The executor (E02-10)

`Executor.Run(intent)` in `services/payment-engine` drives a single-chain intent through authorize, prepare, sign, submit and track, using ports: `PolicyDecider`, `signer.Signer`, `chain.Client` (one per network), `ProtocolAdapter` and `EvidenceRecorder`. Cross-chain intents are refused (`ErrCrossChainNotDriven`) until their adapters exist.

| State | What a run does |
|---|---|
| `REQUESTED` | Expired: `FAILED expired`. Asks the policy: approve → `AUTHORIZED`; block → `FAILED policy_blocked` (nothing is prepared or signed); review → stops, `WaitReview`. A policy that errors or answers with a non-decision never approves; the intent stays `REQUESTED`. |
| `AUTHORIZED` | If a submission is recorded, sends it. Otherwise: protocol check (`FAILED protocol_refused`), prepare (a refusal by the chain is `FAILED prepare_failed`; the chain being down is an error and a retry), sign (`FAILED signer_refused` when the signer refuses or answers for another account; a signer that is down is a retry), **record the signed transaction**, then submit. Accepted → `SUBMITTED`. Ambiguous → evidence, then `SUBMITTED`. Rejected, or a request the chain calls malformed → the hash is read first: if the chain holds the transaction the intent is `SUBMITTED` (with evidence), otherwise `FAILED submit_rejected`. |
| `SUBMITTED` | Reads the hash. Failed on chain → `FAILED chain_failed`. Succeeded but not the payment asked for (payer, payee, amount, reference) → `FAILED result_mismatch`. Succeeded and final → `SOURCE_CHAIN_CONFIRMED`; not final yet → `WaitChain`. Not found: written off (`FAILED not_included`) only when the chain's latest ledger is past the transaction's last valid ledger **and a read of the hash made after that finality read is still not found** (a first read may predate the last ledgers of the window), otherwise `WaitChain`. |
| `SOURCE_CHAIN_CONFIRMED`, terminal | Nothing: settlement takes over. The executor never moves an intent to `VERIFIED`. |

Resumable by construction. A run keeps nothing in memory: it reads the intent, does what the state calls for, and every move is a compare-and-set (a run that loses a race reads the winner's state and goes on). The signed transaction is recorded **before** it is sent and is the only one ever sent for the intent; a run that starts again finds it and sends the same transaction (the network counts it once), and nothing is rebuilt or re-signed once it exists. Before it exists nothing has been sent, so building again is safe. Evidence that cannot be recorded stops the step before it acts. A test kills the process at every dependency call of a full run, before and after the call takes effect, and checks that the payment is made exactly once, the state sequence is `AUTHORIZED, SUBMITTED, SOURCE_CHAIN_CONFIRMED` and one submission is recorded.

Two things differ from the table above, on purpose and until settlement exists (EPIC-10): the executor, not settlement, moves `SUBMITTED → SOURCE_CHAIN_CONFIRMED` (from the chain's own result, matched to the intent, never from an adapter's claim; the actor in the audit event is `system:payment-engine`), and the evidence it records is what the settlement module will read. Concurrent runs for one intent never pay twice (the first recorded submission wins) but repeat work; a run that would fail the intent first looks again for a submission another run recorded, and a run whose move lost to a failure after it sent leaves a `sent_after_failure` observation. Only the per-intent lock (E02-12) closes these races completely. The signer is shown the prepared payload; the executor cannot read it (that is the adapter's format), so what the chain client builds is trusted to be what was asked and is checked afterwards, against the result.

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
