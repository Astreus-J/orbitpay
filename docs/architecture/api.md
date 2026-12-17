# API architecture

Status: conventions are **Accepted** in [ADR-0014](../decisions/0014-api-style-and-errors.md) and partly implemented (`/healthz`, `/v1/meta`, problem details, request IDs). The resource list below is **planned** and will be fixed by the OpenAPI contract as each endpoint lands.

## Style

- REST over HTTPS, JSON, described by an **OpenAPI 3.1** contract in [`apps/api/openapi/openapi.yaml`](../../apps/api/openapi/openapi.yaml). The contract is edited in the same PR as the endpoint.
- **Versioning** in the path (`/v1`). Within a major version changes are additive. A breaking change ships as `/v2` with an announced deprecation window for `/v1`. `GET /v1/meta` reports the API version.
- **Errors** are RFC 9457 `application/problem+json` everywhere, including 404 and 405. Fields: `type` (a stable URN such as `urn:orbitpay:problem:not-found`), `title`, `status`, `detail`, `request_id`. Clients branch on `type`, not on `detail`.
- **Request IDs.** Every response carries `X-Request-Id`. A well-formed inbound value is propagated; anything else is replaced, so clients cannot inject into logs.
- **Idempotency.** Mutating payment calls require an `Idempotency-Key` header. Same key and same body returns the original result; same key and a different body is a `409` (`urn:orbitpay:problem:idempotency-key-reused`). Keys are scoped per agent. The rule is implemented in the payment engine ([domain model](domain-model.md#idempotency-implemented)); the endpoint that exposes it is E02-07.
- **Pagination.** Cursor-based, `limit` capped, stable ordering.
- **Money** is a string integer in the smallest unit plus asset and decimals. Never a JSON float.
- **Time** is RFC 3339 UTC.

## Planned resources

| Method and path | Purpose | Epic |
|---|---|---|
| `GET /v1/capabilities` | Which protocols, networks and assets this instance supports, with gate status | EPIC-02 |
| `GET /v1/networks`, `GET /v1/assets` | Network and asset discovery | EPIC-02 |
| `POST /v1/payment-intents` | Create an intent (idempotent) | EPIC-02 |
| `GET /v1/payment-intents/{id}` | State, decision, attempts, evidence | EPIC-02 |
| `POST /v1/payment-intents/{id}/execute` | Request execution once authorized | EPIC-02 |
| `POST /v1/payment-intents/{id}/settlement-report` | Client reports a protocol settlement (for example an x402 response) to be verified | EPIC-04 |
| `GET /v1/payment-intents/{id}/receipt` | Verified receipt and evidence | EPIC-10 |
| `GET/POST /v1/policies`, `POST /v1/policies/{id}/versions` | Manage policies | EPIC-06 |
| `POST /v1/policy-evaluations` | Dry-run a decision without creating an intent | EPIC-06 |
| `GET /v1/approvals`, `POST /v1/approvals/{id}/decision` | Human approval for `REVIEW` | EPIC-06 |
| `POST /v1/routes/quote` | Evaluate routes (gated) | EPIC-07 |

## Authentication and authorization

- Agents authenticate with **API credentials**; only a hash is stored, a credential is shown once at creation, and it is never accepted in a URL.
- Credentials are scoped per agent. Authorization checks agent ownership on every resource: an agent can never read or act on another agent's intents.
- Approvers (humans) use a separate scope; an agent credential cannot approve its own `REVIEW`.
- Mutating calls and credential use are written to the audit log.
- Rate limiting per credential, backed by Redis; failure to reach Redis must not disable authentication or idempotency (those rely on PostgreSQL).

**Implemented ([ADR-0018](../decisions/0018-api-credentials.md), E02-08):**

- A credential is `opk_<id>_<secret>` (32 random bytes), sent as `Authorization: Bearer <credential>` and nowhere else. The database holds only an HMAC of the secret under a key kept outside it; comparison is constant time.
- A credential in the URL (a credential id in the query or the path, under any encoding, or a parameter such as `access_token`) is refused before routing with `400` `urn:orbitpay:problem:credential-in-url`, even when the header is right, and never reaches the access log (the logged path is redacted).
- `401` with `WWW-Authenticate: Bearer` for a missing credential (`authentication-required`), a malformed, unknown or wrong one (all `invalid-credential`, indistinguishable) and a revoked one (`credential-revoked`, told only to a caller that knows the secret); `403` `insufficient-scope` for a valid credential of the other scope; `503` `authentication-unavailable` if the credential store is down (never a 401).
- Scopes are `agent` and `approver`; a credential has exactly one. Endpoints are wrapped in `httpapi.RequireScope` and receive the `Principal` from `httpapi.PrincipalFrom`.
- Credentials are issued and revoked with `credctl`, not through the API: the API's database role can only read them.

**Not implemented yet:** writing credential use to the audit log, per-credential rate limiting, ownership checks (they arrive with the first resource endpoint), credential expiry and rotation of the hashing key, an OIDC option for humans.

## Contract testing

The OpenAPI file is the contract. Planned checks: the spec lints in CI; handlers are tested against the spec's schemas; the SDK types are generated from it, so drift fails the build.
