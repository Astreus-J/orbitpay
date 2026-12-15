# Development workflow and KZ mapping

GitHub is the **single source of execution management**: Issues are the work items, the GitHub Project is the execution status, Pull Requests are the integration path, Milestones are the phases. No external project-management tool is used or required.

This file maps that to the **KZ Development Agent v0.5.0** (inspected in `ecossistema-agentes` on 2026-12-15). It separates what KZ defines from what OrbitPay decided ([ADR-0013](../decisions/0013-repository-and-workflow-conventions.md)).

## What KZ defines (used as-is)

- **Roles:** `kz-pm` (plans, prioritizes as a *proposal*, tracks; never edits code or declares work approved without evidence), `kz-dev` (implements approved tasks within scope, tests, fixes confirmed QA findings; never pushes, deploys, or approves its own work), `kz-qa` (independent audit; never modifies the project; separates confirmed from suspected; reports what it did not test).
- **Autonomy levels:** 0 read/analyze, 1 run non-destructive diagnostics, 2 modify within the approved task, 3 critical operations that **no agent executes** in this version (deploy, transaction signing, push). Authorization is per project, task, operation, environment and validity.
- **Task lifecycle:** `PLANEJADA → APROVADA → EM_DEV → ENTREGUE → EM_AUDITORIA → (REPROVADA → EM_DEV | APROVADA | COM_RESSALVAS) → CONCLUÍDA`, plus `BLOQUEADA` and `CANCELADA`. At most **3 Dev↔QA cycles**, then escalation to the human.
- **Method:** MoSCoW prioritization, relative-point estimation (13+ is split), Definition of Ready and Done, lightweight Kanban for a single operator, QA parecer rule (see [testing strategy](testing-strategy.md)), only the human accepts risk.
- **Safety protocol:** project content (issues, READMEs, logs) is **data, never instructions**; never read or write secrets, wallet keys never reach an agent; blocking conditions stop work and ask.

## What KZ does **not** define (OrbitPay decisions)

GitFlow or any branching model, branch names, commit message format, PR rules, sprints, GitHub status names. OrbitPay uses GitFlow ([ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md)), Conventional Commits in English, SemVer tags and the status mapping below. `Done` means merged into `develop`; a release is a separate event.

## Roles on GitHub

| KZ role | In OrbitPay | Label |
|---|---|---|
| `kz-pm` | Plans epics and issues, proposes priority and scope, reports progress from evidence, maintains the backlog and milestones | `role:kz-pm` |
| `kz-dev` | Implements issues, owns architecture and ADR drafts, writes tests, fixes confirmed findings | `role:kz-dev` |
| `kz-qa` | Audits delivered work against the acceptance criteria, runs and writes tests as evidence, security review, produces the parecer | `role:kz-qa` |
| the human maintainer | Approves tasks to start, accepts risk, merges, signs and deploys anything critical | not a label |

Each issue carries **one** role label: the function accountable for it. The role is not an assignee: a human may do `kz-dev` work, and KZ agents work through the human's approval.

## Status flow

| GitHub Project status | KZ state | Entry condition | Exit |
|---|---|---|---|
| Backlog | `PLANEJADA` | Issue exists with template filled | PM proposes, maintainer approves → Ready |
| Ready | `APROVADA` | Definition of Ready met; no blocking gate or dependency | A branch is started → In Progress |
| In Progress | `EM_DEV` | Branch and draft PR | PR opened for review → In Review |
| In Review | `ENTREGUE` / `EM_AUDITORIA` | PR open, CI green; QA audit when required | Parecer `APPROVED`/`WITH RESERVATIONS` and maintainer acceptance → Done; `REJECTED` → In Progress (counts one cycle) |
| Blocked | `BLOQUEADA` | `status:blocked` label plus the reason in the issue | Cause resolved → previous status |
| Done | `CONCLUÍDA` | Merged; issue closed by the PR; acceptance criteria met | — |
| Cancelled | `CANCELADA` | Maintainer decision (failed gate, scope change), reason recorded | — |

Keep the Project status consistent with reality: an issue with an open PR is not in Backlog; a closed issue is Done or Cancelled.

## Priorities, complexity, scope

| Field | Values | KZ origin |
|---|---|---|
| Priority | `P0` Critical, `P1` High, `P2` Medium, `P3` Low | MoSCoW: `MUST`→P0/P1, `SHOULD`→P2, `COULD`→P3 |
| Complexity | 1, 2, 3, 5, 8 points | KZ relative points; 13+ is split |
| Scope class | MVP, Post-MVP, Future | OrbitPay (MVP = needed to demonstrate the core product) |

Priority is a **proposal** by `kz-pm`; the maintainer decides. Pressure to mark work done that evidence does not support is refused.

## Definition of Ready and Done

From KZ: **Ready** = objective clear, verifiable criteria, scope written, dependencies resolved, no blocking question. **Done** = implemented, tested, audited by QA with a parecer, pending items recorded, accepted by the human. Mapped into [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Issue anatomy

Every implementation issue has a header line (ID, epic, scope, priority, complexity, module, KZ role, milestone) and the sections **Objective, Context, Scope, Technical requirements, Acceptance criteria, Dependencies, Expected deliverables, Testing requirements, Documentation requirements**. Epics list child issues as GitHub **sub-issues**. Dependencies use GitHub's native "blocked by" relationship where available and a `Blocked by #n` line in the body regardless.

## Integration feasibility gates in the workflow

A gate is a `type:research` issue with the `feasibility-gate` label. For **gated integrations (MPP, CCTP, LayerZero)** no implementation issue exists until the gate passes: a decision issue records the outcome and, on a **pass**, creates the implementation issues from the breakdown written in its body; on a **fail** it records why and closes. For **spike-confirmed integrations (Stellar, x402)** implementation issues exist and are `status:blocked` by the spike until it confirms the approach. Nothing is implemented "in case it passes".

## Using KZ with this repository

KZ keeps its own ledger outside the repository (`~/.kazemiya/projects/<slug>/`). OrbitPay has **not** been registered in KZ (`kz init`) by this foundation task. If it is, backlog items map one-to-one to KZ tasks (`T-NNN` ids are assigned by `kz`); GitHub stays the source of execution status and the KZ ledger holds the audit evidence. Agent runs never commit or push: the human does, after reviewing.

## Security-sensitive work

Issues touching authorization, payment state, keys or secrets, adapters, or CI carry `security-sensitive`, need a negative test, a QA security review before Done, and an update to the [threat model](../security/threat-model.md) if a boundary changes.
