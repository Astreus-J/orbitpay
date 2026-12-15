# Repository conventions

Status: **Proposed** project decisions ([ADR-0013](../decisions/0013-repository-and-workflow-conventions.md)). None of these are defined by KZ; they are OrbitPay's own.

## Layout rules

- A directory exists only when it has real content. No empty placeholders. New top-level directories (`adapters/x402`, `packages/mcp-server`, `contracts/soroban`, `apps/explorer`) appear with their first real issue.
- Go: one module at the root. Libraries and modules are packages; binaries live under `apps/<name>/main.go`. Implementation of a module sits in `internal/`. Boundaries: [modules.md](../architecture/modules.md).
- TypeScript: npm workspaces under `packages/*`; each package has its own `tsconfig`, lint and test config.
- Docs: Markdown in `docs/`, English. One topic per file, relative links only (`go run ./scripts/docscheck` fails on broken links).
- Decisions: ADRs in `docs/decisions/`, numbered, never rewritten, superseded by new ones.
- Scripts: repository tooling in `scripts/`, in Go or POSIX shell. Anything that talks to GitHub is idempotent.

## Naming

| Thing | Convention | Example |
|---|---|---|
| Branch | `type/issue-slug` | `feat/42-payment-intent-entity` |
| Commit / PR title | Conventional Commits, scope = module | `feat(policy): add recipient allowlist rule` |
| Go packages | short, lowercase, no underscores | `lifecycle` |
| Env variables | `ORBITPAY_` prefix, upper snake case | `ORBITPAY_HTTP_ADDR` |
| ADR file | `NNNN-kebab-title.md` | `0007-policy-engine-design.md` |
| API paths | `/v1/<plural-noun>` | `/v1/payment-intents` |
| Problem types | `urn:orbitpay:problem:<kebab-slug>` | `urn:orbitpay:problem:not-found` |
| Backlog IDs | `Enn-nn` in the issue title; epics `EPIC-nn` | `E02-03` |

Conventional Commit types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`, `security`, `ci`. Scopes: `core`, `api`, `payment`, `policy`, `interop`, `settlement`, `stellar`, `x402`, `mpp`, `cctp`, `layerzero`, `sdk`, `mcp`, `explorer`, `infra`, `docs`.

## Files that must never be committed

`.env` and variants, key material (`*.pem`, `*.key`, keystores, `.stellar/`, `secrets/`), build output, `node_modules`. `.gitignore` covers these; secret scanning with push protection is expected to be enabled on the repository ([github-setup.md](github-setup.md)).

## Pull requests

One concern per PR, linked to an issue, small enough to review. The PR template carries the safety checklist.

## Branches, commits and versions (GitFlow)

Defined in [ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md); summary:

| Branch | From | Into | Merge |
|---|---|---|---|
| `feature/<issue>-<slug>`, `bugfix/<issue>-<slug>` | `develop` | `develop` | squash |
| `release/<X.Y.Z>` | `develop` | `main` | merge commit, then tag `v<X.Y.Z>` |
| `hotfix/<X.Y.Z>` | `main` | `main` | merge commit, then tag |
| `main` back-merge | `main` | `develop` | merge commit |

`develop` is the default branch. Commits, PR titles, branch names and docs are in **English**; commits follow Conventional Commits (`type(scope): summary`). Versions follow SemVer, `0.MINOR.PATCH` until a deliberate `1.0.0`; tags exist only on `main`. No version has been released yet.
