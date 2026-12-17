# Deployment architecture

Status: **Proposed**. Only the local development stack and the container image exist. **No production or hosted deployment is defined or allowed at this stage.**

## Runtime topology (target for the demo)

```text
            ┌──────────────── single host / compose / one container group ───────────────┐
 client ──▶ │  reverse proxy (TLS) ──▶  orbitpay-api (one Go binary, stateless)            │
            │                                  │            │                              │
            │                          PostgreSQL 17      Redis 7                            │
            └──────────────────────────────────┼────────────────────────────────────────────┘
                                               ▼
                          Stellar testnet RPC · facilitators · attestation APIs (outbound only)
```

- **One binary.** Background work (tracking, verification, retries) runs as goroutines in the same process, selectable by role flags later if scaling requires splitting ([ADR-0001](../decisions/0001-modular-monolith.md)).
- **Stateless processes.** All durable state is in PostgreSQL. Redis loss may slow things down but must not lose or duplicate a payment ([ADR-0004](../decisions/0004-postgresql-and-redis.md)).
- **Outbound only** to chains and services; no inbound path from chains.

## Environments

| Environment | Purpose | Network | State |
|---|---|---|---|
| Local | Development | Stellar testnet or mocks | Defined: [docker-compose](../../infrastructure/development/docker-compose.yml) |
| CI | Validation | Mocks only | Defined: [ci.yml](../../.github/workflows/ci.yml); image is built, not pushed |
| Demo | Hackathon demonstration | Stellar testnet | **Not defined yet** (backlog, EPIC-15) |
| Production | Real funds | Mainnet | **Out of scope.** Needs an external audit and an explicit decision |

## Container image

[`infrastructure/docker/api.Dockerfile`](../../infrastructure/docker/api.Dockerfile): multi-stage build to a `distroless/static` image running as a non-root user, static binary, no shell. The build version is injected with `-ldflags "-X main.version=..."` and appears in `GET /v1/meta`.

## Configuration and secrets

- Configuration by environment variables with the `ORBITPAY_` prefix, validated at start-up; an invalid value stops the process. Reference: [environment-configuration](../development/environment-configuration.md).
- Secrets (database credentials, API credential hashing pepper, receipt signing key when designed) are supplied through the platform's secret mechanism, never baked into the image or committed. File-based secrets (`*_FILE`) are preferred over plain environment variables once real secrets exist.
- The process refuses `ORBITPAY_STELLAR_NETWORK` other than `testnet`.

## Database

PostgreSQL is the source of truth. Schema changes are forward-only migrations applied explicitly (golang-migrate through `scripts/migrate.sh`, [ADR-0016](../decisions/0016-database-migration-tooling.md); how to run it: [migrations.md](../development/migrations.md)), never auto-applied by the API on start in shared environments. Backups and retention are an operational requirement before any non-demo use.

## Observability

- **Logs:** structured JSON (`log/slog`) to stdout with `request_id`; query strings and credentials are never logged (tested).
- **Metrics and tracing:** Prometheus metrics and OpenTelemetry tracing are planned (EPIC-14); not implemented.
- **Health:** `GET /healthz` is liveness only. A readiness check that probes PostgreSQL and the RPC is planned with the first dependency.

## Release and CI/CD

See [ci-cd.md](../development/ci-cd.md). There is deliberately **no deployment workflow**; adding one is a security-reviewed change.
