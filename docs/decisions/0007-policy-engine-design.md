# ADR-0007: Policy Engine design and enforcement levels

- **Date:** 2026-12-15
- **Origin:** brief (deterministic authorization; decisions `APPROVE` / `REVIEW` / `BLOCK`; not a replacement for wallet security)

## Status

Proposed. The evaluator design is firm enough to start. The **enforcement level beyond advisory** is explicitly undecided and must be settled by the EPIC-06 spike before any claim of stronger protection is made.

## Context

Financial authorization must be deterministic, auditable and reproducible, and must not depend on a model. The brief also states the engine "must not replace cryptographic wallet security". That raises a real question: a decision is only as strong as the thing that honors it. If the agent holds the key, the agent can ignore the decision.

## Decision

### Evaluator

- A **pure function**: `Evaluate(policyVersion, request, spendingState) → Decision`. No I/O, no clock reads, no randomness inside; time and state are inputs. Same inputs always give the same output.
- `spendingState` (period totals) is computed by the caller inside one database transaction with the necessary locks, then passed in; the evaluator never queries.
- **Decision** = `APPROVE | REVIEW | BLOCK`, an ordered list of **reasons** (rule id, outcome, human-readable explanation), the `policy_version`, and an `input_digest`. Stored immutably.
- **Combination:** `BLOCK` wins over `REVIEW`, which wins over `APPROVE`. Default for no matching policy is `BLOCK` (deny by default).
- Policies are **versioned and immutable**; editing creates a new version. A decision always names the version it used.
- **Initial rules:** maximum transaction value; daily and periodic limits; allowed networks; allowed assets; recipient allowlist; agent-specific permissions; human-approval requirement (thresholds, new recipient, cross-chain).
- **Independence:** the engine depends only on the shared kernel. It does not know protocols, adapters or chains.
- **Auditability:** every decision is recorded with its inputs' digest; a replay command re-evaluates a stored request against the stored version and must match.

### Enforcement levels (the honest part)

| Level | Description | Ships |
|---|---|---|
| A — Advisory / SDK-enforced | SDK obtains a decision before building or signing and refuses on non-`APPROVE` | MVP |
| B — Signer-gated | Decision is a signed, short-lived token bound to the payload digest, verified by a signer before signing | Post-MVP, spike first |
| C — On-chain | A Soroban smart account enforces limits at authorization time | Future, needs a justified contract |

Documentation and marketing may only claim the level actually shipped.

## Alternatives considered

- **LLM-assisted approval.** Rejected: violates the deterministic and reproducible requirement and is open to prompt injection.
- **A general rules DSL or embedded policy language (Rego, CEL) from day one.** Powerful, but widens the attack and review surface. Start with typed rules; revisit when rule variety demands it.
- **Evaluate inside the adapters.** Duplicates logic and makes policy depend on protocols. Rejected.
- **On-chain only.** The right end state for some users, but requires contracts, audits and wallet support the MVP cannot deliver.

## Consequences

- Reproducibility and easy testing (table-driven, property-based, concurrency tests for period limits).
- Period limits are a **concurrency problem**, not a pure one: two simultaneous payments must not both pass. Handled by the surrounding transaction and tested explicitly.
- The advisory limitation must be visible in README, SECURITY and SDK docs.
- Level B and C each need their own ADR when pursued.
