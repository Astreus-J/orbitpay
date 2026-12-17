# Code quality standards

Status: tools and rules below are **configured and enforced in CI** unless marked planned.

## Go

- `gofmt` and `goimports` clean (CI fails otherwise).
- `go vet`, `go build`, `go test -race -count=1`.
- `golangci-lint` v2 with `default: standard` plus `bodyclose`, `depguard`, `errorlint`, `gosec`, `misspell`, `unparam` ([.golangci.yml](../../.golangci.yml)).
- **Module boundaries are lint rules** (`depguard`): services must not import `apps/` or `adapters/`; adapters must not import `apps/`; **no file but a `_test.go` imports the test signer** (`services/payment-engine/signer/signertest`), which holds a run-time-generated testnet key. A test over every source file of the module (`signer/boundary_test.go`) enforces the same rule, so removing the lint rule is not enough to let one through.
- Errors: wrap with `%w`, compare with `errors.Is/As`; no swallowed errors; errors cross module boundaries as typed values, and the API maps them to problem types in one place.
- Context: first parameter on anything that does I/O; always honor cancellation.
- No `panic` for control flow; no package-level mutable state outside `main`.
- Logging: `log/slog`, structured, never log secrets, query strings, credentials or payloads that contain them.
- Money is an integer in smallest units; never `float`.
- Time and randomness are injected (kernel `Clock`, `IDGenerator`) in domain code so tests are deterministic.
- Comments explain *why*; exported identifiers have doc comments.

## TypeScript

- `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`; ESM only.
- ESLint with `typescript-eslint` strict config; `npm run lint` and `npm run typecheck` are separate CI steps.
- No `any`; narrow unknown input with type guards (see the problem-details parser).
- The SDK never transmits private keys; code that touches signing is security-sensitive and reviewed as such.

## Commits, PRs and reviews

- Conventional Commits in English; feature branches squash-merged into `develop`; PR linked to an issue ([ADR-0015](../decisions/0015-gitflow-branching-and-versioning.md)).
- Review checks: acceptance criteria met; failure paths tested; no secret; boundaries respected; docs/ADR updated.
- Code touching authorization, payment state, key handling, adapters or CI needs an explicit security review (label `security-sensitive`).

## Dependencies

Add deliberately and justify in the PR. Prefer the standard library. Lockfiles are committed. Do not add code without a declared license. Dependabot proposes updates weekly, grouped by minor/patch.

## Documentation

Public behavior changes update the OpenAPI file and docs in the same PR; architecture changes update an ADR. `go run ./scripts/docscheck` runs in CI.

## Planned

`govulncheck` and `npm audit` in CI, secret scanning, coverage reporting with thresholds on money, policy and state-machine packages.

OpenAPI lint runs in CI as part of `npm run lint` (Redocly CLI, pinned).
