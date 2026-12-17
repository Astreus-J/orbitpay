# ADR-0014: API style, versioning and errors

- **Date:** 2026-12-15
- **Origin:** brief (REST + OpenAPI; API-first; consistent error handling; API versioning)

## Status

Accepted for: REST + OpenAPI 3.1, major version in the path, RFC 9457 problem details, request IDs (all implemented and tested). **Idempotency-Key semantics are implemented in the payment engine for intent creation (E02-05) but not yet exposed over HTTP; pagination is Proposed.** Both wait for the first payment endpoint (E02-07).

## Context

Clients are both humans writing SDK code and agents parsing responses. They need one predictable error shape, stable contracts and safe retries on payment calls.

## Decision

1. REST over HTTPS with JSON, described by an OpenAPI 3.1 file in `apps/api/openapi/`, edited in the same PR as the behavior.
2. Major version in the path (`/v1`); additive changes only within a major version; breaking changes go to a new major with a deprecation window.
3. Errors are `application/problem+json` (RFC 9457), including routing errors (404, 405). `type` is a stable URN (`urn:orbitpay:problem:<slug>`); `request_id` echoes `X-Request-Id`. Clients branch on `type`.
4. Every response has `X-Request-Id`; a valid inbound id is propagated, an invalid one replaced.
5. Mutating payment endpoints take an `Idempotency-Key`; same key with the same body replays the original response; same key with a different body returns `409`. Scoped per agent. The conflict is the problem type `urn:orbitpay:problem:idempotency-key-reused`; a missing or invalid key is `400` `urn:orbitpay:problem:idempotency-key-invalid`. *(Engine implemented; HTTP in E02-07.)*
6. Amounts are integer strings in the smallest unit with asset and decimals; timestamps RFC 3339 UTC.
7. Cursor pagination with a capped `limit`. *(Proposed.)*
8. The access log records the path, never the query string or headers.

## Alternatives considered

- **GraphQL.** Flexible reads, harder to secure and cache for a payment surface, and not in the brief.
- **gRPC.** Efficient, poor fit for browser and agent tooling that expects HTTP+JSON, and not in the brief.
- **Header or media-type versioning.** Less visible; path versioning is easier to route and document.
- **Ad-hoc error bodies.** Rejected: every client would re-learn each endpoint.
- **A branded error domain URL** (for example `https://orbitpay.dev/problems/...`). Avoided because no such domain is owned; URNs carry no promise of a resolvable page.

## Consequences

- SDK errors map directly to problem types; the TypeScript client already does.
- The OpenAPI file becomes a tested contract (lint, schema tests, type generation) as tracked in EPIC-11 and EPIC-14.
- Adding an endpoint costs a spec change; that is intended.
