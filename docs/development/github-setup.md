# GitHub setup

How the OrbitPay repository on GitHub is configured, what was **confirmed** to be in place, and what a maintainer still has to do by hand. GitHub is the single execution platform ([workflow.md](workflow.md)); no other project-management tool is used.

Every statement in "Confirmed state" was read back from the GitHub API after being applied. Anything not in that table is not claimed.

## Scripts

All scripts live in [`scripts/github/`](../../scripts/github/). They are idempotent unless noted, take the repository as an argument and default to `Astreus-J/orbitpay`.

| Script | Does | Needs | Run state |
|---|---|---|---|
| `setup-repo.sh` | Labels, milestones M1–M8, squash and merge-commit merges (rebase off), delete-branch-on-merge, topics, private vulnerability reporting, Dependabot alerts and security updates, secret scanning with push protection | `repo` scope, admin on the repository | Run and read back |
| `apply-ruleset.sh` | Creates or updates the `main protection` and `develop protection` rulesets from `ruleset-main.json` and `ruleset-develop.json` | Admin; **both branches must exist and the CI jobs must have run once** | Run and read back (see "Confirmed state") |
| `setup-project.sh` | Creates the "OrbitPay Development" Project, its fields and Status options, links it to the repository and adds every issue with field values | **`project` scope** (`gh auth refresh -s project`, interactive) | **Not run**: the available token has no `project` scope |

The backlog (epics, issues, sub-issue links, dependencies) was created by a generator whose source data is not part of this repository; the resulting issues on GitHub are the source of truth, and [`docs/planning/backlog.md`](../planning/backlog.md) is a generated snapshot of them.

## Confirmed state

| Item | State | How it was confirmed |
|---|---|---|
| Repository | `Astreus-J/orbitpay` (organization account, display name "Astreus"), **public**, description "Open-source financial infrastructure for autonomous agents.", pushed (`main` holds the initial foundation commit, no tag). It was created under a personal account and **transferred** to the organization; issues, labels and milestones moved with it | `gh repo view`; `GET /repos/{repo}` |
| Branches | `main` (released code, protected) and `develop` (integration, **default branch**, protected). GitFlow per [ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md) | `GET /repos/{repo}` (`default_branch`) |
| Merge settings | Squash and merge commits allowed, rebase merges disabled; head branches deleted on merge; commit titles taken from the PR title | `GET /repos/{repo}` |
| Rulesets | `main protection` (merge commits only) and `develop protection` (squash or merge commits): both active, **no bypass actors**, deletion and force-push blocked, pull request required with 0 approvals, required checks `go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue`, `gitflow` | `GET /repos/{repo}/rulesets/{id}` |
| CI | `ci.yml` (5 jobs) passed on the initial push to `main`; all 7 required checks passed on the pull request that introduced GitFlow | `gh run list`, `gh pr checks` |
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
2. **Decide who else gets access.** Nobody besides the maintainer was added. Required approvals are **0** because a single maintainer cannot approve their own pull request; raise it to 1 when a second reviewer exists (edit both ruleset files and rerun `scripts/github/apply-ruleset.sh`).
3. **Cut the first release when ready**, following the procedure in ADR-0015. Nothing has been tagged. Until then `main` stays at the initial commit.
4. **Handle the Dependabot pull requests** opened against `main` before `develop` existed (major bumps: TypeScript 7 and a Go 1.27 base image). Dependabot now targets `develop`; close or retarget the old ones after reviewing them.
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
- **Required approvals**: see step 2.
- **GitHub Actions secrets, environments, deployments**: none. Nothing deploys, and no credential is needed by the current workflows. Testnet keys, when needed, are generated at run time and never stored.
- **Branch protection on classic rules**: replaced by the ruleset.
- **Discussions, Pages, wiki**: not needed yet.

## Sub-issues and dependencies

Epics own their child issues as native **sub-issues**, and each issue lists `Blocked by:` entries in its body and, where GitHub accepted it, as native "blocked by" links. The body list is authoritative if the two ever disagree. The exact result of the linking pass is in [Backlog verification](#backlog-verification).

## Backlog verification

Read back from the API on the final repository (`Astreus-J/orbitpay`) after the backlog was created and the repository was transferred:

| Check | Result |
|---|---|
| Items created | 140 = 15 epics (`type:epic`) + 125 issues (the 125th, E01-09 / #142, was added for the GitFlow change) |
| Sub-issue links | 125 of 125 issues linked to their epic; spot-checked summaries on EPIC-01, 04, 08 and 12 report 9, 9, 3 and 6 children |
| Native "blocked by" links | 166 of 166 accepted by the API (no failures recorded); spot-check: the foundation CI issue blocks 10 others |
| Milestone assignment | Open issues per milestone M1–M8: 12, 26, 13, 16, 13, 20, 22, 18 = 140 |
| Classification | MVP 105, Post-MVP 16, Future 4 issues |

Not verified: that every issue body renders as intended in the web UI (only sampled through the API), and that the Project exists (it does not yet; see "What the maintainer must do").
