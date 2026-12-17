# API architecture

Status: conventions are **Accepted** in [ADR-0014](../decisions/0014-api-style-and-errors.md) and implemented (`/healthz`, `/v1/meta`, problem details, request IDs, `Idempotency-Key`). Of the resource list below, `POST /v1/payment-intents` and `GET /v1/payment-intents/{id}` are implemented (E02-07); the rest is **planned** and is fixed by the OpenAPI contract as each endpoint lands.

## Style

- REST over HTTPS, JSON, described by an **OpenAPI 3.1** contract in [`apps/api/openapi/openapi.yaml`](../../apps/api/openapi/openapi.yaml). The contract is edited in the same PR as the endpoint.
- **Versioning** in the path (`/v1`). Within a major version changes are additive. A breaking change ships as `/v2` with an announced deprecation window for `/v1`. `GET /v1/meta` reports the API version.
- **Errors** are RFC 9457 `application/problem+json` everywhere, including 404 and 405. Fields: `type` (a stable URN such as `urn:orbitpay:problem:not-found`), `title`, `status`, `detail`, `request_id`. Clients branch on `type`, not on `detail`.
- **Request IDs.** Every response carries `X-Request-Id`. A well-formed inbound value is propagated; anything else is replaced, so clients cannot inject into logs.
- **Idempotency.** Mutating payment calls require an `Idempotency-Key` header. Same key and same body returns the original result; same key and a different body is a `409` (`urn:orbitpay:problem:idempotency-key-reused`). Keys are scoped per agent. The rule is implemented in the payment engine ([domain model](domain-model.md#idempotency-implemented)) and exposed by `POST /v1/payment-intents`.
- **Pagination.** Cursor-based, `limit` capped, stable ordering.
- **Money** is a string integer in the smallest unit plus asset and decimals. Never a JSON float.
- **Time** is RFC 3339 UTC.

## Payment intents (implemented, E02-07)

The contract is [`apps/api/openapi/openapi.yaml`](../../apps/api/openapi/openapi.yaml); this is what it does not say in a schema.

- `POST /v1/payment-intents` needs an agent credential and an `Idempotency-Key`. The body has `payer`, `payee` (`network`, `address`), `amount` (`value`, a string integer in the asset's smallest unit, and its `asset`), `destination` (an asset), `protocol` (`kind` `direct` or `x402`, and a `reference`) and `expires_at` (RFC 3339). The agent is the credential's: an `agent_id` in the body is refused, as is any other unknown field. Field names are matched exactly, so `PAYER` is not `payer`.
- `201` creates; `200` with `Idempotent-Replayed: true` returns the original intent as it is now; `409` `idempotency-key-reused` for the same key with other terms (the answer never repeats either set of terms). Of many parallel calls with one key, one creates.
- `422` `invalid-payment-intent` carries `errors`: every invalid field at once, each as `{field, code}` (codes such as `invalid_amount`, `unsupported_asset`, `invalid_address`, `invalid_expiry`). The values the caller sent are never echoed. An invalid request does not use up the key.
- `400` for a missing or invalid key (`idempotency-key-invalid`) or a body that is not the documented JSON (`invalid-request`), `413` above 16 KiB, `415` for a body that is not `application/json`.
- `GET /v1/payment-intents/{id}`: an agent reads only its own intents. An id that does not exist, is malformed, or belongs to another agent gets the same `404`, decided in the payment engine (`GetIntent`), not in the handler.
- Failures of a dependency are `500` `internal-error` (the store's message is logged with the request id and never sent) or `503`; the answer to a failed creation says it is safe to retry with the same key.
- Every answer carries `X-Request-Id`. Every problem document, and every answer that carries an intent, is `Cache-Control: no-store`. The domain-to-problem mapping is in one file, `apps/api/internal/httpapi/intents.go`.
- **Only the Stellar testnet is enabled.** The catalog the API runs with holds the two assets of the Stellar adapter (lumens, id `native`, and testnet USDC, id `USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5`, both with 7 decimals) and its address check (a plain `G...` account address in upper case; muxed, contract, seed and lower-case forms are refused). Any other network or asset answers `422` `unsupported_asset`. Creating an intent only records it: nothing in the process prepares or submits the payment yet (E02-10, E03-05).
- The endpoints are served only when the API has its database login and the credential key ([environment-configuration.md](../development/environment-configuration.md)); otherwise those paths are `404` and the log says why.

## Planned resources

| Method and path | Purpose | Epic |
|---|---|---|
| `GET /v1/capabilities` | Which protocols, networks and assets this instance supports, with gate status | EPIC-02 |
| `GET /v1/networks`, `GET /v1/assets` | Network and asset discovery | EPIC-02 |
| `POST /v1/payment-intents` | Create an intent (idempotent). **Implemented** | EPIC-02 |
| `GET /v1/payment-intents/{id}` | State; decision, attempts and evidence follow with their epics. **Implemented** (state and terms) | EPIC-02 |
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

**Not implemented yet:** writing credential use to the audit log, per-credential rate limiting, credential expiry and rotation of the hashing key, an OIDC option for humans.

## Contract testing

The OpenAPI file is the contract.

- **Lint:** `npm run lint:openapi` (Redocly CLI, version pinned in `package.json`, rules in `redocly.yaml`) runs inside `npm run lint` in CI.
- **Handlers against the spec:** `apps/api/internal/httpapi/contract_test.go` drives the real handlers and checks every answer against the file: the status must be documented for the operation, the body must satisfy the response's JSON Schema, and the declared headers must be present. A documented response that no test produces fails the suite, and the documented request example must be accepted by the server as written.
- **Planned:** the SDK types are generated from the file, so drift fails the build (E11-01).
