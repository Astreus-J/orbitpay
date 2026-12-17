# ADR-0016: Database migration tooling

- **Date:** 2026-12-17
- **Origin:** issue #18 (E02-02), required by [ADR-0004](0004-postgresql-and-redis.md) ("migrations are forward-only and explicit; the tool is chosen in EPIC-02") and blocking E02-03 (schema v1) and E02-05 (idempotency)

## Status

Accepted. The choice rests on the measurements below, run on 2026-12-17. What would overturn it: a release of `goose` or `dbmate` that serializes concurrent runners, or a defect in `golang-migrate` found when the first real schema lands (E02-03).

## Context

The constraint (ADR-0004, [deployment](../architecture/deployment.md)): migrations are **explicit**, **forward-only**, and **never applied automatically by the API on start** in shared environments. Money-handling state lives in PostgreSQL, so a migration that runs twice, half-applies or leaves the schema in an unknown state is a correctness problem, not an inconvenience.

Three tools were installed at pinned versions and exercised against a real PostgreSQL 17 (`postgres:17-alpine`, Docker, a throwaway container) with the same two-migration set, a broken third migration (a valid `CREATE TABLE` followed by an `INSERT` into a missing table), and two runners started at the same moment. Versions: `goose` v3.30.2, `golang-migrate` v4.20.1, `dbmate` v2.39.0 (all current on 2026-12-17, taken from the Go module proxy).

| Check | goose | golang-migrate | dbmate |
|---|---|---|---|
| Two migrations apply; a second run is a no-op | yes | yes | yes |
| Broken migration: exit status | 1 | 1 | 2 |
| After the failure | statements rolled back, no version recorded | statements rolled back, **version marked dirty**: every later run refuses until someone runs `force` | statements rolled back, no version recorded |
| Two runners at once, a migration that creates a table | the second fails; applied once | both exit 0; the second waits for the lock and reports "no change"; applied once | the second fails; applied once |
| Two runners at once, a migration that only inserts | **applied twice, both exit 0** (two rows inserted, two version rows) | not run separately; the lock above is what serializes the runners | the second fails on the version primary key; applied once |
| Where the connection string goes | `GOOSE_DBSTRING` (environment) | only the `-database` flag, so the password is on the command line; the URL without a password plus `PGPASSWORD` in the environment works | `DATABASE_URL` (environment) |
| Forward-only files | up-only file accepted | up-only file accepted | **every file must contain a `-- migrate:down` block** (empty is accepted) |
| File discovery | | any file named `NNN_x.up.<anything>` is read as a migration (a stray `.sql.off` file was applied) | |
| Empty directory | exit 1 | exit 1 | exit 2 |

Other facts from the tools' own `--help` output: the `goose` CLI loads `./.env` by default (`-env`), which in this repository would read the compose password file.

Not evaluated by running: **Atlas** (v1.4.0). By its public description it is declarative (desired-state diffing) with a versioned mode; adopting it means a second model that this issue did not ask for, and its edition and licence split was not reviewed. It stays a candidate if the team later wants schema linting.

## Decision

Use **golang-migrate v4.20.1** through a thin wrapper, [`scripts/migrate.sh`](../../scripts/migrate.sh).

- It is the only one of the three that **serializes concurrent runners** (a PostgreSQL advisory lock). With two operators, two CI jobs or two deploy workers, a migration still runs once. `goose` applied a migration twice without any error.
- The tool is **not in `go.mod`**. The wrapper runs `go run` on the pinned version (verified through the Go checksum database), so the API binary cannot link a migration library, and nothing in the API can run migrations on start. Any attempt to import it shows up as a `go.mod` change in review.
- **Forward-only is enforced by the wrapper**, not by trust: it offers only `up`, `version` and `force`, refuses `down`, `drop` and `goto`, and refuses any file in `db/migrations` that is not `NNNNN_description.up.sql` (numbered from `00001`, no gaps, no repeats). That also closes the permissive file matching of the tool.
- **The password never goes on a command line.** The wrapper passes it as `PGPASSWORD` and builds a URL without it. The default `sslmode` is `disable` only for a loopback host and `verify-full` otherwise.
- **CI** (`migrations` job in `ci.yml`) applies `db/migrations` to a fresh PostgreSQL 17 service, runs `up` twice, and runs [`scripts/migrate/selftest.sh`](../../scripts/migrate/selftest.sh), which proves on every run: good migrations apply, a broken one fails the run and is rolled back, bad names and gaps are refused before the database is touched, `down` is refused, two runners apply once, and the password is not on any command line.
- Migrations are applied by an operator or a deploy step with the **schema owner** role. The API's runtime role gets only the privileges it needs (E02-03).

Conventions for the files are in [`db/migrations/README.md`](../../db/migrations/README.md); the commands are in [migrations.md](../development/migrations.md).

## Alternatives considered

- **goose.** Clean failure handling and environment-based configuration, but two simultaneous runners applied a non-conflicting migration twice with exit 0. A lock exists in its library API, not in the CLI; using it would mean writing and owning a Go command that imports `goose` and a PostgreSQL driver, which puts a migration library in `go.mod`. Rejected.
- **dbmate.** Safe under concurrency (the loser fails on the version key and rolls back) and configured through the environment. It requires a `-- migrate:down` block in every file, which contradicts "forward-only" and would need a lint to keep those blocks empty. A reasonable second choice: if the dirty-state behavior of `golang-migrate` proves painful, this is the one to switch to.
- **Atlas.** Not exercised; see above.
- **A runner written in this repository.** About a hundred lines plus a PostgreSQL driver as a new dependency, and the lock, the version table and the failure handling would be ours to get right. Not worth it while tested tools exist.

## Consequences

- **The dirty state is a manual step.** After a failed migration, `golang-migrate` refuses to run until the version is set with `scripts/migrate.sh force N`. Because a migration file runs in one transaction, a failed one left nothing behind (measured), so `N` is the previous version, or `-1` (no version) when the first migration failed: `force 0` is a trap, because it stores a version that no file matches and every later run fails (found in review, measured, and now refused by the wrapper). The runbook is in [migrations.md](../development/migrations.md).
- **Statements that cannot run in a transaction** (`CREATE INDEX CONCURRENTLY`) are not allowed in a migration without a further ADR.
- **The version is pinned in `scripts/migrate.sh` and in nothing Dependabot watches.** Bumping it is a manual change; the self-test is what to run when it moves. A follow-up could add a scheduled check.
- `go run` compiles the tool on first use (about 2 seconds with a warm cache, more on a cold one).
- The `migrations` job is new and is **not yet a required status check**. Making it required means changing both rulesets; that is a separate decision.
- **Not verified:** a TLS connection (`verify-full`) was never exercised, only loopback without TLS; `force N-1` and `force -1` are exercised by the self-test only on a loopback connection; more than two concurrent runners were not tried; nothing ran on Windows.
