# ADR-0017: PostgreSQL driver and where the stores live

- **Date:** 2026-12-17
- **Origin:** issue #47 (E02-06), the first Go code that talks to PostgreSQL; E02-05 (idempotency) and the policy and evidence stores will reuse the decision

## Status

Accepted. What would overturn it: a defect in `pgx` found by the concurrency tests of E02-05, or a decision to extract a module into its own service (then its store moves with it).

## Context

Two choices had to be made together, because the first Go code that uses PostgreSQL sets the pattern for the rest.

**Driver.** Checked on 2026-12-17 against the Go module proxy, in a scratch module:

| | `github.com/jackc/pgx/v5` | `github.com/lib/pq` |
|---|---|---|
| Latest release | v5.13.0 (2026-11-11), `go 1.25.0` | v1.12.3 (2026-04-03) |
| Licence | MIT | not reviewed |
| Dependencies pulled in | pgpassfile, pgservicefile, puddle/v2, `golang.org/x/sync`, `golang.org/x/text` | not measured |
| Interfaces | native API and `database/sql` | `database/sql` only |

The store needs transactions with an error classification by SQLSTATE and constraint name (a duplicate key on the primary key means "exists", anything else is a failure), a connection pool the composition root can size and close, and context cancellation that reaches the server. `pgx` offers these natively (`pgxpool`, `pgconn.PgError` with `ConstraintName`).

**Placement.** [modules.md](../architecture/modules.md) said stores live "inside the module's `internal/`". That cannot hold: `internal/` is invisible to `apps/api`, the composition root that has to build the store, and it would pull a driver into `services/`, which may import only the standard library, the kernel and itself (`services/payment-engine/imports_test.go`, and depguard). Adapters already have a place: `adapters/` implements ports and may not import `apps/` ([ADR-0001](0001-modular-monolith.md)).

## Decision

1. Use **`pgx` v5** (`pgxpool` and its native transaction API) for every PostgreSQL access. It is a normal dependency in `go.mod`, imported only under `adapters/`.
2. **PostgreSQL stores live in `adapters/postgres`** and implement the ports their module defines (`paymentengine.IntentStore` first). The module keeps the port, the types and the rules (what an event is, how it is hashed, what a transition is); the adapter only does I/O. The module never imports the adapter.
3. **The caller owns the pool.** The package takes a `*pgxpool.Pool`: credentials, TLS and pool size belong to the composition root. It is expected to connect as a member of `orbitpay_api`, so the database enforces the privileges and the state guard even if the Go code is wrong.
4. **The clock is injected** (`kernel.Clock`) so tests control time; all instants are truncated to the microsecond the database stores, so what was written reads back equal and audit hashes can be recomputed from stored rows.
5. Integration tests carry the build tag `integration`, fail (not skip) when `ORBITPAY_DB_PASSWORD` is not set, and create and drop one scratch database per test. CI runs them with `-race` in the `migrations` job.

## Alternatives considered

- **`database/sql` with `lib/pq`.** Works, but gives less direct access to SQLSTATE and constraint names than `pgx`'s native error type, and has no native pool control. Not chosen for those reasons; no defect of `lib/pq` was measured.
- **`pgx` through `database/sql`.** Possible, and loses the same native features.
- **Store in `services/<module>/internal/`.** Rejected above: invisible to the composition root, and it puts a third-party driver into a package tested to import none.
- **An ORM or query generator.** Not needed for three tables; revisit if the number of queries grows. Plain SQL keeps every statement reviewable next to the migration that defines the table.

## Consequences

- `go.mod` gains `pgx` and its small dependency set; Dependabot watches them like any other module.
- `modules.md` is corrected: the table prefix of the payment-engine is `core_` (as merged in schema v1) and its store is `adapters/postgres`.
- `services/` stays free of third-party code; the rule is tested, not only written.
- Every future store follows this shape. The idempotency store (E02-05) will add its own file in `adapters/postgres` and reuse the test harness.
- Not verified: TLS with `verify-full` against a real server (tests connect to a loopback container with `sslmode=disable`), PostgreSQL versions other than 17, and behaviour behind a connection pooler such as PgBouncer.
