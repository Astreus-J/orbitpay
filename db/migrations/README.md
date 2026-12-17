# Database migrations

PostgreSQL schema changes live here, one file per change, applied explicitly with [`scripts/migrate.sh`](../../scripts/migrate.sh). The tool and the reasons for it are in [ADR-0016](../../docs/decisions/0016-database-migration-tooling.md); how to run it is in [migrations.md](../../docs/development/migrations.md).

## Rules

- **Name:** `NNNNN_short_description.up.sql`, numbered from `00001` with no gaps and no repeats. The description is lower-case letters, digits and underscores.
- **Forward-only:** there are no `.down.sql` files. To undo a change, add a new migration that does it.
- **Immutable:** a migration that has been merged is never edited, renamed or deleted. Fix a mistake with a new migration.
- **Atomic:** one file runs in one transaction. Do not put statements in a migration that cannot run inside a transaction (such as `CREATE INDEX CONCURRENTLY`) without an ADR that says how a failure is repaired.
- **Grants:** nothing is granted by default. A migration that creates a table grants the API role (`orbitpay_api`) exactly what it needs, by column where it can (`GRANT UPDATE (state, updated_at)`), and adds a case to [`db/tests/schema.sql`](../tests/schema.sql) for every constraint and every privilege it relies on.
- **Module-prefixed tables:** a table is named after the module that owns it (`core_payment_intents`, not `payment_intents`; `access_credentials` for the access module). `scripts/migrate/schematest.sh` requires every constraint of a `core_` or `access_` table to be named in `db/tests/schema.sql`.
- **No key material, no real data:** a column never holds a private key, seed or secret, and a migration never seeds production data.
- Two branches that add the same number conflict on purpose: the one that merges second renumbers its file.

`scripts/migrate.sh` refuses any file here that breaks the naming rules, and CI applies every migration to a fresh PostgreSQL and runs the schema tests.
