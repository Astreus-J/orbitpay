# GitHub setup

How the OrbitPay repository on GitHub is configured, what was **confirmed** to be in place, and what a maintainer still has to do by hand. GitHub is the single execution platform ([workflow.md](workflow.md)); no other project-management tool is used.

Every statement in "Confirmed state" was read back from the GitHub API after being applied. Anything not in that table is not claimed.

## Scripts

All scripts live in [`scripts/github/`](../../scripts/github/). They are idempotent unless noted, take the repository as an argument and default to `Astreus-J/orbitpay`.

| Script | Does | Needs | Run state |
|---|---|---|---|
| `setup-repo.sh` | Labels, milestones M1–M8, squash-only merges, delete-branch-on-merge, topics, private vulnerability reporting, Dependabot alerts and security updates, secret scanning with push protection | `repo` scope, admin on the repository | Run and read back |
| `apply-ruleset.sh` | Creates or updates the `main protection` ruleset from `ruleset-main.json` | Admin; **`main` must exist and the CI jobs must have run once** | **Not run** (nothing is pushed yet) |
| `setup-project.sh` | Creates the "OrbitPay Development" Project, its fields and Status options, links it to the repository and adds every issue with field values | **`project` scope** (`gh auth refresh -s project`, interactive) | **Not run**: the available token has no `project` scope |

The backlog (epics, issues, sub-issue links, dependencies) was created by a generator whose source data is not part of this repository; the resulting issues on GitHub are the source of truth, and [`docs/planning/backlog.md`](../planning/backlog.md) is a generated snapshot of them.

## Confirmed state

| Item | State | How it was confirmed |
|---|---|---|
| Repository | `Astreus-J/orbitpay` (organization account, display name "Astreus"), **public**, description "Open-source financial infrastructure for autonomous agents.", empty (no push yet). It was created under a personal account and **transferred** to the organization; issues, labels and milestones moved with it | `gh repo view`; `GET /repos/{repo}` |
| Merge settings | Squash only; merge commits and rebase merges disabled; head branches deleted on merge | `GET /repos/{repo}` |
| Wiki | Disabled; Issues enabled | `GET /repos/{repo}` |
| Topics | `ai-agents`, `golang`, `mcp`, `payments`, `soroban`, `stellar`, `typescript`, `x402` | `GET /repos/{repo}` |
| Private vulnerability reporting | Enabled | `GET /repos/{repo}/private-vulnerability-reporting` |
| Dependabot alerts / security updates | Enabled | `GET /repos/{repo}/vulnerability-alerts` (204); `security_and_analysis` |
| Secret scanning and push protection | Enabled (re-enabled after the transfer, which had reset them to disabled) | `security_and_analysis` |
| Labels | 36 OrbitPay labels (type, priority, module, role, scope, status and the special ones; `good first issue` and `help wanted` are GitHub defaults that were kept) plus the unused GitHub defaults `accessibility`, `duplicate`, `invalid`, `question`, `wontfix` | `GET /repos/{repo}/labels` |
| Milestones | M1–M8, no due dates | `GET /repos/{repo}/milestones` |

Default labels `bug`, `documentation` and `enhancement` were removed because they duplicate the `type:*` taxonomy. `status:ready` and `status:in-review` do not exist on purpose: those states live in the Project's Status field, not in labels.

## What the maintainer must do

Order matters.

1. **Review the license decision.** [ADR-0012](../decisions/0012-license.md) is *Proposed*. `LICENSE` is the unmodified Apache-2.0 text; the appendix placeholder `[yyyy] [name of copyright owner]` is left as is until the copyright holder is confirmed. The repository is public, so this should not wait long.
2. **Make the first push.** Nothing has been committed or pushed. The maintainer decides what the first commit contains and pushes `main` (Conventional Commit message, for example `chore: initialize OrbitPay foundation`).
3. **Let CI run once**, then confirm the six jobs `go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue` appear. The workflows have **not** run on GitHub yet; they were exercised only through their local equivalents ([ci-cd.md](ci-cd.md)). If a job name differs, fix `ruleset-main.json` before the next step.
4. **Apply the ruleset:** `scripts/github/apply-ruleset.sh`. It has no bypass actors, so afterwards even the maintainer changes `main` through pull requests. It requires linear history, squash merges and the six checks. It requires **0 approving reviews** because a single maintainer cannot approve their own PR; raise it when a second reviewer exists.
5. **Grant the `project` scope and create the Project:** `gh auth refresh -s project`, then `scripts/github/setup-project.sh`. The script has never been executed; read it before running and expect to adjust it if GitHub's Projects API has changed.
6. **Create the Project views by hand.** Saved views cannot be created through `gh` or the documented GraphQL mutations:

   | View | Layout | Group / filter | Sort |
   |---|---|---|---|
   | Backlog | Table | Filter `-status:Done,Cancelled`; group by Milestone | Priority, then Complexity |
   | Board | Board | Columns by Status; filter `-scope:future` | Priority |
   | Roadmap | Roadmap | Milestone as the date field substitute; group by Epic (parent issue) | Milestone |
   | By Module | Table | Group by Module | Priority |
   | Critical Path | Table | Filter `label:priority:P0`; show "blocked by" | Milestone |

   No dates are set anywhere; milestones carry objectives and exit criteria, not due dates.
7. **Set the Project's built-in workflows** (UI only): item added → Status `Backlog`; item closed → Status `Done`; pull request merged → Status `Done`.
8. **Check the organization's own policies.** The repository now lives in the `Astreus-J` organization (free plan). Transferring it reset secret scanning and push protection to *disabled*; they were re-enabled afterwards and read back (see above). Review organization-level defaults so a later change does not switch them off again, and decide who besides the maintainer gets access (nobody was added).

## What is deliberately not configured

- **`CODEOWNERS`**: no owners or reviewers have been named by the project, and none are invented. Add it when real maintainers exist.
- **Required approvals**: see step 4.
- **GitHub Actions secrets, environments, deployments**: none. Nothing deploys, and no credential is needed by the current workflows. Testnet keys, when needed, are generated at run time and never stored.
- **Branch protection on classic rules**: replaced by the ruleset.
- **Discussions, Pages, wiki**: not needed yet.

## Sub-issues and dependencies

Epics own their child issues as native **sub-issues**, and each issue lists `Blocked by:` entries in its body and, where GitHub accepted it, as native "blocked by" links. The body list is authoritative if the two ever disagree. The exact result of the linking pass is in [Backlog verification](#backlog-verification).

## Backlog verification

Read back from the API on the final repository (`Astreus-J/orbitpay`) after the backlog was created and the repository was transferred:

| Check | Result |
|---|---|
| Items created | 139 = 15 epics (`type:epic`) + 124 issues |
| Sub-issue links | 124 of 124 issues linked to their epic; spot-checked summaries on EPIC-01, 04, 08 and 12 report 8, 9, 3 and 6 children |
| Native "blocked by" links | 165 of 165 accepted by the API (no failures recorded); spot-check: the foundation CI issue blocks 10 others |
| Milestone assignment | Open issues per milestone M1–M8: 11, 26, 13, 16, 13, 20, 22, 18 = 139 |
| Classification | MVP 104, Post-MVP 16, Future 4 issues |

Not verified: that every issue body renders as intended in the web UI (only sampled through the API), and that the Project exists (it does not yet; see "What the maintainer must do").
