# ADR-0001: Modular monolith over microservices

- **Date:** 2026-12-15
- **Origin:** project brief ("prefer a modular monolith initially; avoid unnecessary microservices")

## Status

Accepted.

## Context

OrbitPay has several clearly separable concerns (payment engine, policy, interoperability, settlement) and many external integrations. The team is small and the first target is a working hackathon MVP that must remain a credible foundation.

Money-moving code benefits from transactional consistency: authorizing, recording an attempt and changing state should commit together. Distributed transactions across services would add failure modes exactly where correctness matters most.

## Decision

Build one deployable Go process composed of modules with enforced boundaries ([modules.md](../architecture/modules.md)). Modules are Go packages in a single module; each hides its implementation under `internal/`; dependencies are one-directional and checked by lint. Each module owns its tables.

Extraction into a separate service is allowed later, per module, when a measured need appears (independent scaling, isolation of a risky component, separate release cadence). It is not a goal.

## Alternatives considered

- **Microservices from the start.** Independent scaling and deployment, but network calls and distributed consistency between payment, policy and settlement, plus operational overhead, for no current benefit. Rejected for the MVP.
- **Unstructured monolith.** Fastest at first, but boundaries erode and the policy engine stops being pure. Rejected: boundaries are the point.
- **Separate Go modules per service in one repo (workspace).** More ceremony around versioning and imports with little gain at this size. Revisit if an extraction happens.

## Consequences

- One process to run, test and deploy; transactions span modules where needed.
- Boundaries rely on discipline plus tooling (compiler-enforced `internal/`, `depguard` rules). Reviews must watch for leaks.
- A hot module cannot be scaled alone until extracted.
- Directory names in the repository (`services/...`) describe modules, not deployables.
