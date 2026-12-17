# CI/CD strategy

Status: CI is **configured** in `.github/workflows/`. The five required jobs of `ci.yml` passed on GitHub for the initial commit on `main` (`migrations` was added later and is not required yet); the PR-validation jobs only run on pull requests and are verified through the pull request that introduced them (see [github-setup.md](github-setup.md)).

## Principles

- CI validates; it does not deploy. **There is no deployment workflow at this stage**, and adding one is a security-reviewed change.
- Workflows reference only code that exists. A job is added in the same PR as the code it checks.
- Least privilege: top-level `permissions: contents: read`; no secrets are needed or available to CI.
- Third-party actions are pinned to a **commit SHA** with the version in a comment; Dependabot proposes updates.
- Fast feedback: jobs run in parallel; superseded runs are cancelled.

## Workflows

| Workflow | Trigger | Jobs (required checks in bold) |
|---|---|---|
| [`ci.yml`](../../.github/workflows/ci.yml) | pull request; push to `main` or `develop` | **`go`** (gofmt, vet, build, test with `-race`), **`go-lint`** (golangci-lint v2.16.0), **`typescript`** (`npm ci`, lint, typecheck, test, build), **`docs`** (`go run ./scripts/docscheck`), **`docker-build`** (image build, compose config; nothing pushed); `migrations` (applies `db/migrations` to a fresh PostgreSQL service, runs the schema tests, the PostgreSQL intent-store tests with `-race` and the pipeline self-test; not a required check yet) |
| [`pr-validation.yml`](../../.github/workflows/pr-validation.yml) | pull request opened/edited/synchronized | **`linked-issue`**: the PR body must reference an issue (`Closes #n`, `Refs #n`); not required for `release/*` PRs and the `main` into `develop` back-merge. **`gitflow`**: branch names and base/head combinations ([ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md)), and a Conventional Commit title. Both skipped for Dependabot |
| [`dependabot.yml`](../../.github/dependabot.yml) | weekly | Go modules, npm, GitHub Actions, Docker base images; pull requests target `develop` |

The seven required status checks are `go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue` and `gitflow`; they are in [`ruleset-main.json`](../../scripts/github/ruleset-main.json) and [`ruleset-develop.json`](../../scripts/github/ruleset-develop.json).

## Merge flow (GitFlow, [ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md))

```text
feature/* ─▶ PR to develop (Closes #n) ─▶ required checks green ─▶ review ─▶ squash merge ─▶ develop
release/*  ─▶ PR to main  (merge commit) ─▶ tag vX.Y.Z ─▶ PR main to develop (merge commit)
```

`main` only holds released code and every commit on it is tagged. Releases (tags, container publication, SDK publication) are **not yet cut**: the release procedure is defined, the first release and what gets published are not (backlog E15-09, E11-09).

## Local verification (what was actually run when this was written)

| Check | Result |
|---|---|
| `gofmt -l .` | clean |
| `go vet ./...` | clean |
| `go test ./... -race -count=1` | pass (config, httpapi, lifecycle, docscheck) |
| `golangci-lint run ./...` (v2.16.0) | 0 issues |
| `npm run lint` / `typecheck` / `test` / `build` | pass; 4 SDK tests |
| `docker build` + run of the API image | built; `/v1/meta` 200, unknown route 404 problem+json, `pubnet` refused with exit 1 |
| `docker compose config` | valid |
| YAML parse of workflows, templates, compose, lint config | valid |
| `go run ./scripts/docscheck` | ok (links, ADR sections, ADR index) |
| **Not run:** the workflows on GitHub Actions; OpenAPI schema lint (the tool is not pinned in the repo yet); `shellcheck` on scripts | — |

## Planned additions (backlog, EPIC-14 and EPIC-01)

`govulncheck`, `npm audit`, dependency review, OpenAPI lint and contract tests, coverage thresholds for money/policy/state packages, an opt-in testnet integration workflow (manual dispatch, no secrets in the repo, testnet keys generated at run time), container image scanning, release automation after a release ADR.
