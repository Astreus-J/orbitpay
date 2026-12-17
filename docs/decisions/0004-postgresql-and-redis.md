# ADR-0004: PostgreSQL as source of truth, Redis as non-authoritative

- **Date:** 2026-12-15
- **Origin:** project brief (PostgreSQL; Redis for cache and jobs)

## Status

Accepted.

## Context

Payment state, policy history and audit trails must be durable, consistent and queryable, and some updates (idempotency, period limits, state transitions) need transactions and row-level locking. Some workloads (rate limiting, short-lived caches, job scheduling) are ephemeral.

## Decision

- **PostgreSQL is the only source of truth** for intents, decisions, approvals, evidence, receipts, audit events, API credentials (hashed) and policies.
- **Redis is non-authoritative.** Allowed uses: rate-limit counters, caches of derivable data, job queues whose jobs can be reconstructed from PostgreSQL. Forbidden: idempotency records, spending counters used for authorization, payment state. The system must remain correct if Redis is flushed.
- Idempotency and period limits use PostgreSQL transactions and locks.
- Migrations are forward-only and explicit. The migration tool is golang-migrate behind `scripts/migrate.sh` ([ADR-0016](0016-database-migration-tooling.md)).

## Alternatives considered

- **PostgreSQL only.** Simplest, and `SKIP LOCKED` queues are viable. Redis stays in the plan because the brief names it and rate limiting benefits from it, but it is introduced when the first real use appears.
- **Redis for spending counters.** Fast but turns a cache loss into a policy bypass. Rejected.
- **Event store / append-only everything.** More machinery than the MVP needs. The audit log is append-only; the rest is relational.

## Consequences

- Correctness never depends on Redis; its failure degrades performance and rate limiting, not integrity.
- The local stack ships both services; Redis is configured without persistence locally.
- Period-limit and idempotency paths must be designed around transactions (and tested for races).
