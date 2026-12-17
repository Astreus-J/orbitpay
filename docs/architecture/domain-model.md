# Core domain model

Status: **Proposed**, except the shared kernel below, which is implemented. Field lists are the intended shape, not a schema; the schema is created by the issues in EPIC-02.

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
| **Money** | `asset` (network + asset id + decimals), `amount` as an integer in the asset's smallest unit. Never floating point. Mind per-chain precision: Stellar USDC has 7 decimals, CCTP messages use 6. Implemented in `services/kernel` (see below). |
| **PaymentIntent** | Root of the lifecycle. `id`, `idempotency_key`, `agent_id`, `payer`, `payee`, `amount`, `source` and `destination` (network, asset), `protocol_context` (direct, x402 requirement, MPP challenge), `state`, `route_kind`, `expires_at`, timestamps. |
| **Policy / PolicyVersion / Rule** | Immutable versions. A rule has a type (`max_amount`, `period_limit`, `network_allow`, `asset_allow`, `recipient_allow`, `requires_approval`, ...), parameters and an effect. Editing creates a new version. |
| **PolicyDecision** | Result of evaluating one intent: `decision` (`APPROVE` / `REVIEW` / `BLOCK`), ordered `reasons` (rule id, outcome, explanation), `policy_version`, `input_digest`, `evaluated_at`. Immutable. |
| **ApprovalRequest** | Created by `REVIEW`. Status, approver identity, decision time. Approval moves the intent to `AUTHORIZED`; it does not rewrite the original decision. |
| **ExecutionAttempt** | One submission of a transaction: network, tx hash, submitted-at, observed status. An intent may have more than one attempt (retry after a definite failure), never two live ones. |
| **RoutePlan / Leg** | For cross-chain: ordered legs (for example Stellar burn, attestation, destination mint) each with its adapter and normalized status. |
| **Evidence** | Observed fact: `kind` (`stellar_tx_result`, `cctp_attestation`, ...), source reference, content digest, `observed_at`, verifier version. Evidence is what lets a state advance. |
| **Receipt** | Final record for a `VERIFIED` payment: intent, decision, evidence digests, final state; a digest and, once designed, a signature. |
| **AuditEvent** | Append-only record of who/what changed what and why. Hash-chained so tampering is detectable ([ADR-0009](../decisions/0009-settlement-verification-model.md)). |

## Shared kernel (implemented)

`services/kernel` holds the value types every module uses. It imports only the Go standard library (checked by a test and by `depguard`).

| Type | Rules |
|---|---|
| `Network` | CAIP-2 chain id (`stellar:testnet`, `eip155:11155111`); namespace 3-8 chars `[-a-z0-9]`, reference 1-32 chars `[-_a-zA-Z0-9]`. The only network constant is `StellarTestnet`; there is none for a production network. |
| `Asset` | `Network` + asset id (1-128 printable ASCII, no spaces) + `Decimals` (0-18). Comparable: the same id with 7 and with 6 decimals are **different** assets. |
| `Money` | `Asset` + non-negative `int64` count of the smallest unit (the range of a Stellar amount). No constructor takes a float. `ParseMoney` accepts only plain decimals (no sign, exponent, separators or leading zeros) and refuses more fractional digits than the asset has: extra digits that carry value are `ErrPrecisionLoss`, redundant trailing zeros are `ErrInvalidAmount` (one spelling per amount). `Add`, `Sub` and `Cmp` fail across assets and on the zero-value `Money{}` (`IsValid`); `Add` fails on overflow and `Sub` on a negative result. |
| Precision | `Rescale` moves the decimal point between two asset representations that an explicit **`Equivalence`** states to be the same unit (`NewEquivalence(usdcStellar7, usdcEvm6)`), so a value cannot be relabelled as an unrelated asset; it fails with `ErrAssetMismatch` if the value's asset is not on either side. It **fails with `*PrecisionLossError`** (matches `ErrPrecisionLoss`) if value would be dropped; the error carries the converted value and the remainder. `SplitRescale` is the explicit lossy form: it returns the converted value *and* the remainder, so `converted * 10^k + remainder == original`. 1.0000001 USDC at 7 decimals to 6 decimals leaves a remainder of 0.0000001. The `Equivalence` is created in one reviewed place (an adapter or configuration), not at each call site. |
| `ID` | `<prefix>_<26 lowercase base32 chars>` (128 bits), for example `pi_...`. A struct with no exported fields: the only sources are `ParseID(want, s)`, which rejects other kinds and non-canonical spellings, and an `IDGenerator`. The zero `ID` is invalid. Prefixes `agt` and `pi` are reserved for the Agent and PaymentIntent entities that arrive with EPIC-02. |
| `Clock`, `IDGenerator` | Interfaces domain code receives. `SystemClock` (wall time only: compare instants, do not measure durations with it) and `RandomIDs` for production; `FakeClock` and `SequentialIDs` for deterministic tests. |

## PaymentIntent and its creation (implemented)

`services/payment-engine` (package `paymentengine`) implements the `PaymentIntent` aggregate and the creation use case. Implemented now: the core terms, the `REQUESTED` start state, validation, and the ports. Not yet: the idempotency key (E02-05), persistence and state compare-and-set (E02-03, E02-06), policy and execution (EPIC-06, E02-10).

| Aspect | Rule |
|---|---|
| Terms | `agent_id`, `payer` and `payee` (`AccountRef`: network + address), `amount` (`Money` in the source asset), `destination` (asset the payee receives), `protocol` (kind + opaque reference), `expires_at`. Immutable: there are no setters and accessors return copies. Changing a term means a new intent. |
| Start state | `REQUESTED`. The route (`SINGLE_CHAIN` or `CROSS_CHAIN`) is derived: it is cross-chain exactly when the destination asset is on another network. |
| Validation | Positive amount; source and destination assets enabled in the `Catalog`; a route from source to destination enabled (same network means the same asset, there is no swap; cross-network routes must be listed explicitly); payer on the source network and payee on the destination network; each address is validated and **canonicalised** per network by the `Catalog` (`CanonicalAddress`), and only the canonical form is stored and compared; network and address are capped at 256 bytes before any catalog sees them; payer is not payee (compared in canonical form, so two spellings of one account are one account); expiry present, in the future and at most `MaxExpiry` ahead; protocol kind is `direct` (no reference) or `x402` (a reference to the requirement it answers is required); there is no `mpp` kind because that integration has not passed its gate. Violation fields use one scheme: `payer.network`, `payer.address`, `payee.network`, `payee.address`, `amount`, `amount.asset`, `destination`, `expires_at`, `protocol`, `agent_id`. All violations are returned together in a `*ValidationError` whose sentinel errors (`ErrInvalidAmount`, `ErrInvalidAddress`, ...) match with `errors.Is`. |
| Ports | `IntentStore` (`Create`, returns `ErrIntentExists`), `Catalog`, and the kernel's `Clock` and `IDGenerator`. Implementations of `Catalog` and `IntentStore` must be safe for concurrent use. The module never imports adapters or apps. |
| Failure kinds | Invalid terms are a `*ValidationError`, returned before an id is generated or the store is called. A failing store or id source is returned wrapped and is never a validation error. |
| Not here | Real address formats. The Stellar canonicaliser belongs to the Stellar adapter (E03-03) and is injected through the `Catalog`; until then only test doubles exist. An asset is matched on network, id **and decimals**, and error messages show the decimals. |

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
