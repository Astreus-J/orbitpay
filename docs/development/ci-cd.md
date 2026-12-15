# CI/CD strategy

Status: CI is **configured** in `.github/workflows/`. Whether it passes on GitHub is **not verified**: nothing has been pushed. The commands it runs were run locally (see "Local verification").

## Principles

- CI validates; it does not deploy. **There is no deployment workflow at this stage**, and adding one is a security-reviewed change.
- Workflows reference only code that exists. A job is added in the same PR as the code it checks.
- Least privilege: top-level `permissions: contents: read`; no secrets are needed or available to CI.
- Third-party actions are pinned to a **commit SHA** with the version in a comment; Dependabot proposes updates.
- Fast feedback: jobs run in parallel; superseded runs are cancelled.

## Workflows

| Workflow | Trigger | Jobs (required checks in bold) |
|---|---|---|
| [`ci.yml`](../../.github/workflows/ci.yml) | pull request; push to `main` | **`go`** (gofmt, vet, build, test with `-race`), **`go-lint`** (golangci-lint v2.16.0), **`typescript`** (`npm ci`, lint, typecheck, test, build), **`docs`** (`go run ./scripts/docscheck`), **`docker-build`** (image build, compose config; nothing pushed) |
| [`pr-validation.yml`](../../.github/workflows/pr-validation.yml) | pull request opened/edited/synchronized | **`linked-issue`**: the PR body must reference an issue (`Closes #n`, `Refs #n`); skipped for Dependabot |
| [`dependabot.yml`](../../.github/dependabot.yml) | weekly | Go modules, npm, GitHub Actions, Docker base images |

The six bold names are the required status checks in [`ruleset-main.json`](../../scripts/github/ruleset-main.json).

## Merge flow

```text
branch ─▶ PR (Closes #n) ─▶ required checks green ─▶ review ─▶ squash merge ─▶ main
```

`main` is always releasable. Releases (tags, container publication, SDK publication) are **not defined yet** and will be decided with an ADR before the first one.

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
