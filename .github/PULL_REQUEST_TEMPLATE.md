<!-- Base branch: `develop` for feature/* and bugfix/*. Only release/* and hotfix/* target `main`.
     The title must be a Conventional Commit in English: `type(scope): summary`. -->

## Linked issue

<!-- Required. `Closes #123` if this PR finishes the issue, `Refs #123` if it is partial work. -->
Closes #

## What changed and why

<!-- The change in a few sentences. The "why" belongs here even when the issue explains it. -->

## How it was verified

<!-- Commands you ran and what you saw. Do not tick a box you did not verify. -->

- [ ] `go vet ./... && go test ./... -race` (if Go changed)
- [ ] `npm run lint && npm run typecheck && npm test` (if TypeScript changed)
- [ ] `go run ./scripts/docscheck` (if docs changed)
- [ ] Acceptance criteria of the issue are met, one by one
- [ ] Tests cover the failure paths, not only the happy path

## Safety checklist

- [ ] No private key, seed, token, or real credential is added to code, tests, logs, fixtures or docs
- [ ] No behavior that moves real funds; testnet and mocks only
- [ ] A payment is never marked settled on submission alone (see `docs/architecture/payment-lifecycle.md`)
- [ ] Module boundaries respected (`docs/architecture/modules.md`)
- [ ] Docs and ADRs updated if a decision or contract changed

## Notes for the reviewer

<!-- Risks, trade-offs, follow-ups. If you changed an ADR-level decision, say so here. -->
