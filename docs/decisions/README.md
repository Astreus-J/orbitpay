# Architecture Decision Records

Decisions that shape OrbitPay are written down here, one file each, numbered in the order they were made. An ADR is not edited to change history: a changed decision gets a new ADR that supersedes the old one, and the old one's status is updated to say so.

Every ADR has these sections: **Status**, **Context**, **Decision**, **Alternatives considered**, **Consequences** (`go run ./scripts/docscheck` fails if one is missing or an ADR is not listed below). Start from [template.md](template.md).

## Statuses

| Status | Meaning |
|---|---|
| **Accepted** | Decided. The brief or the maintainers stated it, or it has been validated. Change it only through a superseding ADR. |
| **Proposed** | A recommendation that depends on something not yet validated. It is the current plan, **not** a final decision. The ADR says what would confirm or overturn it. |
| **Superseded** | Replaced by a later ADR (linked). |
| **Rejected** | Considered and declined (kept so the reasoning is not lost). |

## Index

| ADR | Title | Status |
|---|---|---|
| [0001](0001-modular-monolith.md) | Modular monolith over microservices | Accepted |
| [0002](0002-go-backend.md) | Go for the core backend | Accepted |
| [0003](0003-typescript-sdk.md) | TypeScript for the developer SDK | Accepted |
| [0004](0004-postgresql-and-redis.md) | PostgreSQL as source of truth, Redis as non-authoritative | Accepted |
| [0005](0005-non-custodial-architecture.md) | Non-custodial architecture | Accepted |
| [0006](0006-payment-intent-model.md) | Payment intent model | Proposed |
| [0007](0007-policy-engine-design.md) | Policy Engine design and enforcement levels | Proposed |
| [0008](0008-protocol-adapter-design.md) | Protocol adapter design | Proposed |
| [0009](0009-settlement-verification-model.md) | Settlement verification model | Proposed |
| [0010](0010-stellar-integration-strategy.md) | Stellar integration strategy | Proposed |
| [0011](0011-interoperability-strategy.md) | Interoperability strategy and feasibility gates | Proposed |
| [0012](0012-license.md) | License: Apache-2.0 | Proposed |
| [0013](0013-repository-and-workflow-conventions.md) | Repository and workflow conventions (decisions 1–3 superseded by 0015) | Proposed |
| [0014](0014-api-style-and-errors.md) | API style, versioning and errors | Accepted |
| [0015](0015-gitflow-branching-and-versioning.md) | GitFlow branching, SemVer versioning and English commits | Accepted |
| [0016](0016-database-migration-tooling.md) | Database migration tooling | Accepted |
| [0017](0017-postgresql-driver-and-store-placement.md) | PostgreSQL driver and where the stores live | Accepted |
| [0018](0018-api-credentials.md) | API credentials and the access module | Accepted |

## Why some are "Proposed"

The brief fixed the technology direction (modular monolith, Go, TypeScript, REST + OpenAPI, PostgreSQL, Redis, MCP, non-custodial) and the principles. Those are *Accepted*. Everything derived from them without a validating test or feasibility check, such as the exact intent model, how policy decisions are enforced against signers, and each integration strategy, stays *Proposed* until a spike, a gate or a review confirms it.
