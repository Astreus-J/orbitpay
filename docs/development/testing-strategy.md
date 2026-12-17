# Testing strategy

Status: **Proposed**. "Exists" marks what is implemented today; everything else is planned work in the backlog (EPIC-14 and each feature epic).

## Ground rules

- **Testnet and mocks only.** No test moves real funds. Testnet accounts are created by the test harness at run time; no key is committed.
- **No network in unit tests.** Network-touching tests are integration tests behind an explicit opt-in (build tag or environment flag) and never run on every pull request.
- **Every control has a test that tries to break it.** A limit has a test that exceeds it; an authorization check has a test that calls without it.
- **Failure paths are first-class.** Timeouts, ambiguous submits, hostile responses, partial failures.
- **Never weaken a test to pass the build.** Fix the cause, or open an issue.
- Go: table-driven tests, `-race`, `t.Parallel()` where safe. TypeScript: Vitest.

## Layers

| Layer | Purpose | Tooling | Status |
|---|---|---|---|
| **Unit** | Pure logic: state machine, policy evaluator, money, parsers | `go test`, Vitest | Exists: lifecycle, config, HTTP handlers, SDK client |
| **Integration** | Module plus real PostgreSQL/Redis (containers), and opt-in testnet | `go test` with tags | Partly exists: the migration pipeline (`scripts/migrate/selftest.sh`) and every constraint and privilege of the schema (`scripts/migrate/schematest.sh`, `db/tests/schema.sql`) are tested against a PostgreSQL service in CI; the PostgreSQL intent store (`adapters/postgres`, build tag `integration`: `go test -race -tags integration ./adapters/postgres/`, needs `ORBITPAY_DB_PASSWORD`, fails rather than skips without it) is tested against a PostgreSQL service in CI, one scratch database per test; other modules' integration tests are planned |
| **API contract** | The server behaves as the OpenAPI file says; the SDK matches it | OpenAPI lint and schema checks; generated SDK types | Exists: `npm run lint:openapi` (in CI) and `apps/api/internal/httpapi/contract_test.go`, which checks every answer of the payment-intent endpoints against the file. SDK generation is planned |
| **Adapter conformance** | Every adapter passes one shared suite plus its fixtures | shared suite per port | Exists for `ChainClient` (`services/payment-engine/chain/conformance`, run against the mock chain); no adapter yet |
| **End-to-end** | A full payment through API → policy → mock chain → verified receipt; a recorded testnet run for milestones | compose stack, mock chain | Planned |
| **Security / negative** | Abuse cases from the [threat model](../security/threat-model.md) | per-threat tests | Partly exists (log leakage, mainnet refusal, illegal transitions) |
| **Property / fuzz** | Money conversions, state machine, parsers | `testing/fuzz`, property tests | Exists: a path-reachability test of the state machine; planned: fuzz and property tests for money and parsers |

## Required test families (from the project brief)

| Family | What must be proven | Where |
|---|---|---|
| Payment intent | Created once per idempotency key; terms immutable; expiry honored | integration, unit (EPIC-02) |
| Policy Engine | Each rule approves/blocks/reviews correctly; deny by default; same input same decision; replay of stored decisions matches | unit + property (EPIC-06) |
| Spending limit enforcement | The N+1th payment is blocked; **concurrent** payments cannot jointly exceed a period limit; split payments are aggregated | integration with parallel goroutines (EPIC-06) |
| Recipient restrictions | A payee outside the allowlist is blocked; matching is exact and case-correct for the address format | unit (EPIC-06) |
| Settlement state transitions | Legal moves accepted, illegal rejected, terminal states stay terminal, `VERIFIED` unreachable without confirmation | **Exists**; integration planned (EPIC-10) |
| Failure and retry | Ambiguous submit followed by retry does not double pay; retries are bounded | integration with a fault-injecting mock chain (EPIC-03) |
| Idempotency | Same key + same body replays; same key + different body conflicts; parallel same-key requests produce one intent | integration (EPIC-02) |
| Invalid transactions | Wrong amount/destination/asset, expired, malformed XDR are rejected before signing and before verification | unit + adapter (EPIC-03/04) |
| Unauthorized attempts | No credential, wrong agent, agent trying to approve its own `REVIEW`, executing before authorization | API integration (EPIC-14) |
| Malicious protocol responses | Oversized, malformed, redirecting, amount-mismatched demands and lying facilitators | adapter fixtures + fuzz (EPIC-04/05) |
| Cross-chain timeout and failure | Attestation never arrives; mint fails; burn confirmed but destination not settled ends in explicit `FAILED` with `funds_at_risk` and a recovery path | integration with mocked protocol services; testnet if gate passes (EPIC-07/08) |
| End-to-end payment flow | Agent → SDK → API → policy → sign → submit → confirm → verified receipt | e2e (EPIC-14/15) |

## KZ QA method applied

The KZ `kz-qa` role audits independently of the author: it reads the acceptance criteria and business rules, defines **essential** tests (authentication, authorization, data integrity, money, and the task's business rules; of these, authentication/authorization/integrity are *critical areas*), runs the existing suite, writes reproduction scripts as evidence, separates **confirmed** from **suspected**, and records what it did **not** test. Absence of findings is not proof of security.

Parecer rule used when an issue is audited:

| Condition | Outcome |
|---|---|
| Any confirmed CRITICAL or HIGH open | `REJECTED`: back to development |
| An essential test not executed in a critical area | `REJECTED` |
| Another essential test not executed, a confirmed MEDIUM, or a suspected CRITICAL/HIGH | `APPROVED WITH RESERVATIONS` |
| Only LOW/INFO and essentials executed | `APPROVED` |

Severity scale and the reproducible-evidence requirement follow the KZ QA references. The user (maintainer) is the only one who may accept a residual risk, and that acceptance is recorded in the issue.

## Evidence

Milestone-level evidence (testnet runs, QA audit reports) lives under `docs/integrations/evidence/` and `docs/security/audits/`. It contains hashes, addresses, outputs, never secrets.
