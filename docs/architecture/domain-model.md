# Core domain model

Status: **Proposed**, except the shared kernel, the `PaymentIntent` creation use case, the PostgreSQL intent store (create, read, state compare-and-set) and the schema of intents, idempotency keys and audit events below, which are implemented. Field lists in the entity table are the intended shape; the tables that exist are listed under [Data](#data-schema-v1-implemented).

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

`services/payment-engine` (package `paymentengine`) implements the `PaymentIntent` aggregate and the creation use case. Implemented now: the core terms, the `REQUESTED` start state, validation, and the ports. Not yet: the idempotency key in the use case (E02-05), the PostgreSQL store and state compare-and-set (E02-06; the tables exist, see [Data](#data-schema-v1-implemented)), policy and execution (EPIC-06, E02-10).

| Aspect | Rule |
|---|---|
| Terms | `agent_id`, `payer` and `payee` (`AccountRef`: network + address), `amount` (`Money` in the source asset), `destination` (asset the payee receives), `protocol` (kind + opaque reference), `expires_at`. Immutable: there are no setters and accessors return copies. Changing a term means a new intent. |
| Start state | `REQUESTED`. The route (`SINGLE_CHAIN` or `CROSS_CHAIN`) is derived: it is cross-chain exactly when the destination asset is on another network. |
| Validation | Positive amount; source and destination assets enabled in the `Catalog`; a route from source to destination enabled (same network means the same asset, there is no swap; cross-network routes must be listed explicitly); payer on the source network and payee on the destination network; each address is validated and **canonicalised** per network by the `Catalog` (`CanonicalAddress`), and only the canonical form is stored and compared; network and address are capped at 256 bytes before any catalog sees them; payer is not payee (compared in canonical form, so two spellings of one account are one account); expiry present, in the future **at the microsecond the intent is stored with** (an expiry less than a microsecond ahead is refused: it would be stored equal to the creation time) and at most `MaxExpiry` ahead; protocol kind is `direct` (no reference) or `x402` (a reference to the requirement it answers is required); there is no `mpp` kind because that integration has not passed its gate. Violation fields use one scheme: `payer.network`, `payer.address`, `payee.network`, `payee.address`, `amount`, `amount.asset`, `destination`, `expires_at`, `protocol`, `agent_id`. All violations are returned together in a `*ValidationError` whose sentinel errors (`ErrInvalidAmount`, `ErrInvalidAddress`, ...) match with `errors.Is`. |
| Changing state | `Intent.Transition(to, now)` returns a new intent if `lifecycle.Transition` allows the move (otherwise an error matching `lifecycle.ErrIllegalTransition`) and changes nothing else. The only way a stored state changes is `IntentStore.Transition`, a compare-and-set: see [State changes](#state-changes-and-the-audit-chain). |
| Ports | `IntentStore` (`Create`, `Get`, `Transition`; errors `ErrIntentExists`, `ErrIntentNotFound`, `ErrStateConflict`), `Catalog`, and the kernel's `Clock` and `IDGenerator`. Implementations of `Catalog` and `IntentStore` must be safe for concurrent use. The module never imports adapters or apps. |
| Failure kinds | Invalid terms are a `*ValidationError`, returned before an id is generated or the store is called. A failing store or id source is returned wrapped and is never a validation error. |
| Not here | Real address formats. The Stellar canonicaliser belongs to the Stellar adapter (E03-03) and is injected through the `Catalog`; until then only test doubles exist. An asset is matched on network, id **and decimals**, and error messages show the decimals. |

## Data (schema v1, implemented)

Four migrations in [`db/migrations/`](../../db/migrations/README.md) create the first schema; [`db/tests/schema.sql`](../../db/tests/schema.sql) tests every constraint against a real PostgreSQL (`scripts/migrate/schematest.sh`, run in CI by the `migrations` job). Tables are prefixed with their module: `core_`. There is no store in Go on top of them yet (E02-06).

| Table | What it holds | Enforced by the database |
|---|---|---|
| `core_payment_intents` | One row per `PaymentIntent`: `id`, `agent_id`, `state`, `route_kind`, `payer_address`, `payee_address`, the source asset (`source_network`, `source_asset_id`, `source_decimals`) and `amount`, the destination asset, `protocol_kind` and `protocol_reference`, `expires_at`, `created_at`, `updated_at`. | `state` is one of the eight lifecycle states and `route_kind` one of the two routes. `amount` is a positive `bigint` in the asset's smallest unit (the range of `kernel.Money`). Single-chain means the very same asset (network, id and decimals); cross-chain means another network. Payer and payee cannot be the same account. `direct` has no reference, `x402` needs one, and there is no `mpp`. Ids, networks and asset ids have the formats of the kernel. Payer and payee carry no network column: the payer is on the source network and the payee on the destination network, so the two cannot disagree. A trigger guards the state (below). |
| `core_idempotency_keys` | `(agent_id, idempotency_key)` → `intent_id`, with `request_digest` (SHA-256 hex of the canonical request body). | The primary key is `(agent_id, idempotency_key)`: a second insert with the same key fails whatever its digest, which is what makes parallel creates produce one intent. An intent has at most one key, and the foreign key `(intent_id, agent_id)` makes a key point only at an intent of the same agent. |
| `core_audit_events` | Append-only history of an intent: `seq` (generated), `intent_id`, `event_type`, `actor`, `from_state`, `to_state`, `reason_code`, `prev_hash`, `hash`, `occurred_at`. | Never updated or deleted (below). Hash-chained **per intent**: each event holds the hash of the one before it (64 zeros for the first), and `(intent_id, prev_hash)` is unique, so a chain cannot fork. The database checks the shape of the hashes; computing and verifying them is E10-05. |

### What the schema leaves out on purpose

- **No key material.** Only addresses are stored. No column is named like a key, seed or credential, none is `json`, `jsonb`, `bytea` or `xml`, and a test checks this on every run. The only column with "key" in its name is the client-chosen idempotency key.
- **No free text in audit events.** An event is a closed set of codes: a dotted `event_type`, an `actor` that is `agent:<id>` or `system:<component>`, states, and a `reason_code`. It cannot be used to smuggle a secret or personal data into a table nobody can edit.
- **Not yet:** the failure details of a `FAILED` intent (`failure_stage`, `reason`, `funds_at_risk`, [ADR-0009](../decisions/0009-settlement-verification-model.md)), policies and decisions (EPIC-06), evidence and receipts (EPIC-10), agents and credentials (E02-08). Each arrives with its own migration.

### State changes and the audit chain

`adapters/postgres` implements `IntentStore` ([ADR-0017](../decisions/0017-postgresql-driver-and-store-placement.md)). `Transition(prev, to, actor, reason)`:

1. checks the move against the lifecycle table of the intent's route **before any database access** (an illegal move never leaves the process); the route is the one of the intent the caller holds, so if it differs from the stored one the database's state guard refuses and the store still reports `lifecycle.ErrIllegalTransition`;
2. in one transaction, runs `UPDATE ... SET state = to WHERE id = ... AND state = prev.state`. The row lock makes concurrent moves queue up; the later ones find the state changed, update zero rows and get `ErrStateConflict` with nothing written. Of N callers that make a move from the same state, exactly one wins;
3. in the same transaction, appends an `intent.state_changed` event (`Create` appends `intent.created`), chained to the previous event of the intent;
4. commits. If the event cannot be written, the state change is rolled back with it. If a commit fails with an unknown outcome (a lost connection), the error says so and the caller reads the intent with `Get` before deciding.

The event hash is `paymentengine.AuditEvent.Hash(prev)`: SHA-256 of the lines `orbitpay.audit.v1`, previous hash, intent id, type, actor, from, to, reason and time (truncated to the microsecond, RFC 3339 in UTC with **trailing zeros of the fraction removed**: `2026-12-17T12:00:00Z`, `2026-12-17T12:00:00.5Z`, `2026-12-17T12:00:00.123456Z`; not a fixed six digits), joined by `\n`, an absent value being an empty line. The first event of an intent has 64 zeros as previous hash. The store computes the hash; E10-05 verifies chains with the same function. An actor is `agent:<id>` or `system:<component>` and a reason is a short code, never free text.

What the store does not decide: **who** may cause a move. Any caller with an `Actor` can ask for `VERIFIED` from `SOURCE_CHAIN_CONFIRMED` (the lifecycle allows it); reserving that move for the settlement verifier is the job of the code that calls the store (EPIC-10), and the audit event records who did it.

### State guard

A trigger on `core_payment_intents` is the database's second line behind `lifecycle.Transition`, not a replacement for it: a new intent must start in `REQUESTED`; a terminal intent (`VERIFIED`, `FAILED`) never changes again, not even `updated_at`; and a state changes only along the [lifecycle table](payment-lifecycle.md) of the intent's route (any non-terminal state may move to `FAILED`). So the API's database user cannot insert a payment that is already `VERIFIED`, skip states, move back, or reopen a finished payment. The transition pairs are repeated in the trigger; a Go test (`services/payment-engine/lifecycle/schema_test.go`) fails when they differ from the Go table, and `db/tests/schema.sql` tries every move of both routes. What the trigger does not know: whether the evidence for a move exists. That is the job of the engine and the settlement verifier. The owner can still disable the trigger, like any other.

### Roles

| Role | Can | Cannot |
|---|---|---|
| **Owner** (runs the migrations, [migrations.md](../development/migrations.md)) | Everything on the schema. | Change or delete an audit event: triggers refuse `UPDATE`, `DELETE` and `TRUNCATE` for every role. A superuser or the table owner can still drop those triggers; that is a schema change and shows up in review. |
| **`orbitpay_api`** (a `NOLOGIN` group role; the deployment creates the login user and makes it a member) | `SELECT` and `INSERT` on the three tables; `UPDATE` of `state` and `updated_at` only on intents, along the lifecycle. | `UPDATE` anything else, write a state the lifecycle does not allow, `DELETE` or `TRUNCATE` anything, `UPDATE` or `DELETE` an idempotency key or an audit event, create or alter objects, drop or disable a trigger. |

Nothing is granted by default: a migration that creates a table grants the API role exactly what it needs. A test connects as a login user that is a member of the role, as the API will.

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
