# ADR-0013: Repository and workflow conventions

- **Date:** 2026-12-15
- **Origin:** brief ("do not assume that GitFlow, branch naming, commit conventions, sprint structures or task statuses are defined by KZ ... propose project-specific conventions and record them as decisions")

## Status

Proposed. These are the project's own conventions, chosen for a small team and a fast MVP. Any maintainer may propose changes by ADR.

**Decisions 1, 2 and 3 (branching, merge method, pull request rules) are superseded by [ADR-0015](0015-gitflow-branching-and-versioning.md)**, which adopts GitFlow. They are kept below as written so the history of the decision is not lost; decisions 4–14 still apply.

## Context

The KZ Development Agent v0.5.0 documentation (inspected in `ecossistema-agentes`, 2026-12-15) defines roles, a task lifecycle, a protocol and a method. It was checked for repository conventions:

| Topic | In KZ docs? |
|---|---|
| Roles | **Yes:** `kz-pm`, `kz-dev`, `kz-qa` |
| Task lifecycle states | **Yes:** `PLANEJADA → APROVADA → EM_DEV → ENTREGUE → EM_AUDITORIA → REPROVADA / APROVADA / COM_RESSALVAS → CONCLUÍDA`, plus `BLOQUEADA`, `CANCELADA`; at most 3 Dev↔QA cycles |
| Prioritization and estimation | **Yes:** MoSCoW (`MUST/SHOULD/COULD/WONT`); relative points, items of 13 or more are split |
| Definition of Ready / Done | **Yes** (`pm-planejamento/references/metodo.md`) |
| Process default | **Yes:** lightweight Kanban for one person; Scrum only if the project asks |
| Agent limits | **Yes:** Dev does not push or deploy; Dev does not approve its own work; only the user accepts risk |
| **GitFlow, branch naming, commit message format, PR rules, sprint structure, GitHub status names** | **No.** Not defined. |

(Agent limits this project respects: `kz-dev` needs authorization to commit and never pushes or deploys; `kz-qa` never commits or modifies the project; only the user accepts risk.)

## Decision

1. **Branching (superseded by ADR-0015):** trunk-based. `main` is always releasable; short-lived branches `type/issue-slug` (`feat/42-payment-intent-entity`). No `develop` branch, no GitFlow.
2. **Commits and PR titles (merge method superseded by ADR-0015; Conventional Commits still apply):** Conventional Commits, scope = module. **Squash merge** only; linear history; the PR title is the commit.
3. **Pull requests (superseded by ADR-0015, which adds `develop` and the `gitflow` check):** required for `main`, must reference an issue (`Closes #n` / `Refs #n`, enforced by a workflow), must pass the required checks (`go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue`).
4. **Process:** Kanban, no sprints. Milestones are phases with exit criteria, not time boxes.
5. **GitHub Project statuses mapped to KZ states:**

| GitHub Project status | KZ state | Meaning |
|---|---|---|
| Backlog | `PLANEJADA` | Planned, not yet approved |
| Ready | `APROVADA` | Meets Definition of Ready, approved to start |
| In Progress | `EM_DEV` | Being implemented (and `REPROVADA` returning to dev) |
| In Review | `ENTREGUE` / `EM_AUDITORIA` | PR open: code review and QA audit |
| Blocked | `BLOQUEADA` | Waiting on something named in the issue |
| Done | `CONCLUÍDA` | Merged, accepted |
| Cancelled | `CANCELADA` | Not doing it (for example a failed gate) |

6. **Priorities:** `P0` Critical, `P1` High, `P2` Medium, `P3` Low. Mapping from MoSCoW: `MUST` → `P0` or `P1`, `SHOULD` → `P2`, `COULD` → `P3`; `WONT` is not created as an issue.
7. **Complexity** is KZ relative points `1, 2, 3, 5, 8`. A larger estimate means split.
8. **KZ roles on an issue:** `role:kz-pm` (planning, prioritization, tracking), `role:kz-dev` (implementation, architecture), `role:kz-qa` (audit, tests, security review). A role is the accountable function for the issue, not an assignee. Issues carry exactly one role label.
9. **Scope class:** `scope:mvp`, `scope:post-mvp`, `scope:future`.
10. **Labels vs Project fields:** labels carry what must be visible in issue lists and queryable by CLI and Actions (type, priority, module, role, scope, blocked). The Project adds fields that labels cannot express (Status, Complexity, Target Phase, Milestone view). `status:ready` and `status:in-review` labels were **not** created because Project Status already carries them; `status:blocked` is kept so blocked work is visible outside the Project.
11. **Milestones:** eight, one per phase (see ROADMAP), consolidated from the ten suggested.
12. **Issue IDs:** backlog items carry a stable ID in the title (`E02-03`), epics `EPIC-02`. GitHub issue numbers remain the reference. KZ `T-NNN` task ids are assigned by `kz` if and when issues are imported into a KZ ledger.
13. **CODEOWNERS:** not created: no ownership assignments are known.
14. **Review while there is a single maintainer:** PR and CI are required; required approvals are set to 0 until a second maintainer exists, then raised to 1.

## Alternatives considered

- **GitFlow.** Rejected at the time as ceremony for a project with no release trains; the maintainer later chose it anyway, see ADR-0015.
- **Scrum with sprints.** Suits ritualized teams; KZ itself recommends Kanban for one person. Rejected.
- **Labels only, no Project fields** (or the reverse). Each alone loses something; the split above avoids duplicating the same fact in both.
- **Merge commits or rebase merges.** Noisier history or lost PR context. Squash chosen.

## Consequences

- Contributors have exact rules in CONTRIBUTING; automation checks the ones that matter.
- Mapping to KZ is explicit, so a KZ ledger and GitHub can coexist without ambiguity.
- Several conventions (approvals, labels) change when the team grows; this ADR is where that is decided.
