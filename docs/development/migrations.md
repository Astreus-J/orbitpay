# Database migrations

Status: the tool is chosen ([ADR-0016](../decisions/0016-database-migration-tooling.md)); there are **no migrations yet**: the first schema is E02-03. Everything below about the pipeline is exercised by `scripts/migrate/selftest.sh`; the runbook for a failed migration is derived from that test, not from an incident.

Migrations are **explicit** (an operator or a deploy step runs them; the API never does), **forward-only** (there is no way to go down) and **atomic** (one file, one transaction). The files and their rules are in [`db/migrations/`](../../db/migrations/README.md).

## Apply locally

With the compose stack running ([local-setup.md](local-setup.md)) and `.env` filled in:

```bash
scripts/migrate.sh up
```

It reads `ORBITPAY_DB_PASSWORD` (and the optional `ORBITPAY_DB_HOST`, `_PORT`, `_USER`, `_NAME`, `_SSLMODE`) from the environment; whatever is not set there is read from `.env` at the repository root (plain `KEY=value` lines, read as data, no inline comments; the environment always wins). It can be run from any directory: the defaults are relative to the repository root, and a relative `ORBITPAY_MIGRATIONS_DIR` is relative to where you run it. Other commands: `scripts/migrate.sh version` and `scripts/migrate.sh force N`. `scripts/migrate.sh help` prints the full list. Needs Go (the tool is run with `go run` at a pinned version) and nothing else; no `make`.

## Add a migration

1. Take the next number: `db/migrations/00007_add_core_foo.up.sql` after `00006_...`.
2. Write plain SQL that is safe to run inside a transaction. Name tables after their module (`core_`, `policy_`, ...).
3. `scripts/migrate.sh up` on a fresh local database, then once more (it must say there is nothing to do).
4. Never edit a migration that is merged. If a number clashes with another branch, the later one renumbers.

## If a migration fails

`golang-migrate` marks the database **dirty** at the failed version and refuses to run again:

```text
error: Dirty database version 3. Fix and force version.
```

The failed file ran in one transaction, so nothing from it is left behind (the self-test checks this). To recover:

1. Fix the cause: the SQL in the failed file, or the data it tripped on. The failed file never completed anywhere, so correcting it is the one case where editing a migration is right.
2. Confirm with `psql` that the tables the file creates are absent.
3. Mark the previous version: `scripts/migrate.sh force 2` (for a failure at version 3). If the failed file was **number 1**, there is no previous version: run `scripts/migrate.sh force -1`, which clears the version. `force 0` is refused: it stores a version that no file matches, and every later `up` fails with "no migration found for version 0".
4. Run `scripts/migrate.sh up` again.

If the file had already been applied in another environment (the same number succeeded elsewhere), do not edit it. Treat that as an incident: after step 3, add a new corrective migration instead.

## In CI

The `migrations` job ([ci-cd.md](ci-cd.md)) applies `db/migrations` to a fresh PostgreSQL 17 service, twice, then runs the self-test. To run the self-test locally you need `psql` (or `PSQL` pointing at one, for example `docker exec`) and a database role that may create databases:

```bash
ORBITPAY_DB_PASSWORD=... scripts/migrate/selftest.sh
```

It creates and drops its own scratch databases, one per scenario.

## Not covered yet

Backups, restores and the production runbook (an operational requirement before any non-demo use, see [deployment](../architecture/deployment.md)); the schema owner and runtime roles (E02-03).
