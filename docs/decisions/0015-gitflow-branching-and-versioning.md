# ADR-0015: GitFlow branching, SemVer versioning and English commits

- **Date:** 2026-12-15
- **Origin:** maintainer request after the initial foundation commit: "apply versioning with GitFlow, commits in English". Backlog issue E01-09.

## Status

Accepted. The maintainer chose the model explicitly. It supersedes decisions 1, 2 and 3 of [ADR-0013](0013-repository-and-workflow-conventions.md) (branching, merge method, pull request rules); the rest of ADR-0013 stands.

## Context

ADR-0013 chose trunk-based development because the project had no release trains. The maintainer wants GitFlow: a stable line that only ever contains released code, an integration line for ongoing work, and versioned releases. KZ does not define a branching model, so this is an OrbitPay decision (see ADR-0013, Context).

Constraints that shape how GitFlow is applied on GitHub:

- `Closes #n` in a pull request only closes the issue when the PR merges into the repository's **default branch**. Work lands on `develop`, so `develop` must be the default branch, or issues will not close.
- A squash merge of a release into `main` rewrites history: `develop` then no longer contains the release commit, and the two lines diverge. Releases and hotfixes into `main` therefore use **merge commits**.
- Deleting a pull request's head branch on merge closes other open pull requests from it, so release back-merges cannot rely on the release branch surviving.
- Dependabot opens pull requests against the default branch unless told otherwise.

## Decision

### Branches

| Branch | Created from | Merges into | Purpose | Name |
|---|---|---|---|---|
| `main` | — | — | Released code only. Every commit is a release or hotfix merge and is tagged. | `main` |
| `develop` | `main` | — | Integration branch and repository **default branch**. | `develop` |
| feature | `develop` | `develop` | New capability for one issue. | `feature/<issue>-<slug>` |
| bugfix | `develop` | `develop` | Non-urgent fix for one issue. | `bugfix/<issue>-<slug>` |
| release | `develop` | `main` | Stabilization of a version; only version bump, docs and `bugfix/*` into it. | `release/<X.Y.Z>` |
| hotfix | `main` | `main`, then `develop` | Urgent fix to released code. | `hotfix/<X.Y.Z>` |

`<issue>` is the GitHub issue number, `<slug>` is lowercase English words separated by hyphens, for example `feature/142-adopt-gitflow`. Dependabot uses its own `dependabot/*` branches into `develop`.

### Merging

- `feature/*` and `bugfix/*` into `develop`: **squash merge**. The pull request title becomes the single commit on `develop`.
- `release/*` and `hotfix/*` into `main`: **merge commit**, so release history is preserved and `develop` can take it back without divergence. Then tag `main` (see Versioning).
- After a release or hotfix is merged into `main`, open a pull request **`main` into `develop`** and merge it with a merge commit, so `develop` carries the release and hotfix changes. Title it `chore: merge main into develop after v<X.Y.Z>`.
- `bugfix/*` into `release/*` is allowed for stabilization; nothing else is.
- No direct pushes to `main` or `develop`; both are protected by rulesets with no bypass actors.

A workflow (`gitflow`, required check) enforces the branch names and the base/head combinations above. The squash-versus-merge choice cannot be enforced by rulesets (they allow a set of methods per branch); it is a convention checked in review.

### Pull requests

Every pull request has a Conventional Commit title and, except release pull requests and the `main` into `develop` back-merge, references an issue (`Closes #n` or `Refs #n`, enforced by `linked-issue`). Required checks on both `main` and `develop`: `go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue`, `gitflow`. Required approvals stay at 0 while there is a single maintainer ([ADR-0013](0013-repository-and-workflow-conventions.md), decision 14).

### Commits and language

Commit messages, pull request titles and descriptions, branch names, issue titles, code identifiers and documentation are **written in English**. Commits follow [Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`, imperative mood, scope is the module. Types: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`, `security`, `revert`; `release` is used only for release pull requests. A breaking change adds `!` after the type or a `BREAKING CHANGE:` footer. The `gitflow` check validates the title format; it cannot validate the language, which is a review matter. Conversation in issue comments may use any language.

### Versioning

- **SemVer 2.0.0**, tags `vMAJOR.MINOR.PATCH`, annotated, created only on `main` after a release or hotfix merge.
- Before `1.0.0` the project is `0.MINOR.PATCH`: breaking changes may land in a minor version and are called out in the release notes. `1.0.0` is a deliberate decision, not a date.
- The bump follows the Conventional Commits since the last tag: `feat` raises MINOR, `fix` and `perf` raise PATCH, a breaking change raises MAJOR (MINOR before 1.0.0).
- The HTTP API version (`/v1`, [ADR-0014](0014-api-style-and-errors.md)) is independent of the software version.
- The build version comes from the tag (`git describe --tags`) and is injected with `-X main.version`; the SDK package version in `packages/sdk-typescript/package.json` is set on the release branch.
- Release notes are generated from commit titles when a release is cut. No changelog file exists before the first release.
- **No version has been released or tagged.** What is published as release artifacts (container images, the SDK on a registry) is still undecided and tracked in E15-09 and E11-09.

### Release procedure

1. `git switch -c release/<X.Y.Z> develop`; set versions; only stabilization lands here.
2. Pull request `release/<X.Y.Z>` into `main` titled `release: v<X.Y.Z>`; required checks green; merge commit.
3. Tag `main` with `v<X.Y.Z>` and publish release notes.
4. Pull request `main` into `develop`; merge commit.

Hotfix: the same with `hotfix/<X.Y.Z>` from `main`, patch version, and a `Refs #n` to the incident issue.

### Repository settings

`develop` is the default branch. Squash merge and merge commits are enabled, rebase merge is disabled, and head branches are deleted after merge. CI runs on pull requests and on pushes to `main` and `develop`. Dependabot targets `develop`.

## Alternatives considered

- **Keep trunk-based development (ADR-0013 as written).** Simpler for one maintainer, but the maintainer asked for GitFlow and wants a stable `main` that only holds releases.
- **GitFlow without `develop` as the default branch.** Issues would not close on merge and GitHub would show the release line by default; defeats using GitHub Issues as the source of execution status.
- **Squash merges everywhere.** Squashing releases makes `main` and `develop` diverge; every release would need conflict resolution on the back-merge.
- **Merge commits everywhere.** Noisy history on `develop`; one logical commit per issue is more useful there.
- **Release branches with hotfixes also going through `release/*`.** Adds a second kind of release branch for little benefit at this size; `hotfix/*` from `main` is the standard shape.

## Consequences

- Two protected long-lived branches, two rulesets, one more required check, and a release procedure someone must follow by hand until automation is justified.
- `main` currently holds only the initial foundation commit and has no tag; the first release will be cut from `develop` through a release branch.
- Issues close when work reaches `develop`, not when it is released. The Project status `Done` therefore means "integrated", and a release is a separate event.
- Release and back-merge pull requests are the only ones that skip the linked-issue rule.
- ADR-0013 decisions 1–3 and its GitFlow alternative are superseded; its status line says so.
