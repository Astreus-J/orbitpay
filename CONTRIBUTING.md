# Contributing to OrbitPay

Thanks for helping. OrbitPay is infrastructure that will sit near money, so the rules below are stricter than usual on purpose. They are short.

The full workflow, including how work is tracked and how it maps to the KZ methodology, is in [docs/development/workflow.md](docs/development/workflow.md).

## Ground rules

1. **No secrets, ever.** Do not commit, paste into issues, or log: private keys, seed phrases, API keys, tokens, production credentials. Use testnet and mocks. If you committed one by mistake, tell a maintainer privately and treat it as compromised.
2. **No real funds.** Tests and examples run on testnet or against mocks.
3. **Vulnerabilities are not issues.** Use private reporting ([SECURITY.md](SECURITY.md)).
4. **Do not weaken a test to make a build pass.** Fix the cause, or open an issue explaining why the test is wrong.
5. **A payment is never "settled" on submission.** See [payment lifecycle](docs/architecture/payment-lifecycle.md).

## Find work

Work lives in [GitHub Issues](https://github.com/Astreus-J/orbitpay/issues), grouped by epic and milestone. Look for `good first issue` and `help wanted`. Comment on the issue before starting so two people do not do the same thing. Issues in `Ready` status have met the Definition of Ready; start there.

If your idea has no issue, open one with the right template (feature, task, bug, research). For a large idea, open a feature request or a draft ADR first.

## Workflow

```text
issue ──▶ feature branch from develop ──▶ commits ──▶ pull request to develop ──▶ CI + review ──▶ squash merge ──▶ issue closed
```

1. **Branch from `develop`.** Name it `feature/<issue-number>-<short-slug>` (or `bugfix/...` for a non-urgent fix), in English, for example `feature/42-payment-intent-entity`. `main` only holds released code; do not branch features from it.
2. **Commit in English** with [Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`, imperative mood, scope is the module (`policy`, `stellar`, `sdk`, `api`, ...). Types: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`, `security`, `revert`. Example: `feat(policy): add per-recipient allowlist rule`.
3. **Open a pull request against `develop`** using the template. Its title is a valid Conventional Commit and its body contains `Closes #n` (or `Refs #n` for partial work); the `gitflow` and `linked-issue` checks enforce both.
4. **CI must be green.** Required checks: `go`, `go-lint`, `typescript`, `docs`, `docker-build`, `linked-issue`, `gitflow`.
5. **Review.** Address comments with new commits; do not force-push over a review in progress.
6. **Squash merge into `develop`.** The PR title becomes the commit, and the issue closes because `develop` is the default branch.

Releases and hotfixes go through `release/<X.Y.Z>` and `hotfix/<X.Y.Z>` into `main` with merge commits and SemVer tags `vX.Y.Z`; maintainers run them, see [ADR-0015](docs/decisions/0015-gitflow-branching-and-versioning.md).

These conventions are project decisions, not inherited from anywhere: see [ADR-0013](docs/decisions/0013-repository-and-workflow-conventions.md) and [ADR-0015](docs/decisions/0015-gitflow-branching-and-versioning.md). Propose changes through an ADR.

## Definition of Ready (before starting)

- Objective and acceptance criteria are clear and verifiable by someone else.
- Scope and out-of-scope are written.
- Dependencies are resolved, and any required feasibility gate has passed.
- No open question blocks it.

## Definition of Done (before closing)

- Implemented and tested: unit tests, plus failure-path and negative tests where the issue touches money, authorization or state.
- Acceptance criteria are each demonstrably met.
- Reviewed and audited (see below); pending findings are recorded as issues.
- Docs and ADRs updated when a contract or a decision changed.
- Merged and the issue closed by the PR.

## Testing and quality

Before opening a PR, run what CI runs:

```bash
gofmt -l . && go vet ./... && go test ./... -race
```

```bash
npm run lint && npm run typecheck && npm test
```

```bash
go run ./scripts/docscheck
```

Standards are in [docs/development/code-quality.md](docs/development/code-quality.md) and the strategy in [docs/development/testing-strategy.md](docs/development/testing-strategy.md). In short: table-driven Go tests, no network in unit tests, every control has a test that tries to break it.

## Architecture changes

Anything that changes a module boundary, a public contract (API, SDK, adapter port), the payment state machine, or a security property needs an ADR (copy [the template](docs/decisions/template.md)) in the same PR. ADRs state context, decision, alternatives, consequences and status; unvalidated assumptions are marked *Proposed*, not presented as final.

## Using AI agents

Agents (including KZ agents) are welcome as contributors under the same rules: they work from an issue, never commit secrets, never run anything against real funds, and do not approve their own work. Their output is reviewed like anyone else's.

## Code of conduct

Be respectful and assume good faith. Harassment is not tolerated. Maintainers may remove content and contributors that do not follow this.

## License

By contributing you agree that your contribution is licensed under the [Apache License 2.0](LICENSE).
