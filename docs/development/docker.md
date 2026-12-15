# Docker development environment

Files: [`infrastructure/docker/api.Dockerfile`](../../infrastructure/docker/api.Dockerfile), [`infrastructure/development/docker-compose.yml`](../../infrastructure/development/docker-compose.yml), [`.dockerignore`](../../.dockerignore).

## What it provides

| Service | Image | Purpose | Notes |
|---|---|---|---|
| `postgres` | `postgres:17-alpine` | Source of truth ([ADR-0004](../decisions/0004-postgresql-and-redis.md)) | Volume `postgres-data`; password required from `.env` |
| `redis` | `redis:7-alpine` | Non-authoritative cache and jobs | No persistence locally |
| `api` (profile `api`) | built from the Dockerfile | Exercise the container image | Does not use the database yet |

All ports bind to `127.0.0.1`.

## Commands

```bash
docker compose --env-file .env -f infrastructure/development/docker-compose.yml up -d
```

```bash
docker compose --env-file .env -f infrastructure/development/docker-compose.yml --profile api up --build
```

```bash
docker compose --env-file .env -f infrastructure/development/docker-compose.yml down -v
```

Build the image directly:

```bash
docker build -f infrastructure/docker/api.Dockerfile --build-arg VERSION=dev -t orbitpay-api:dev .
```

## Image properties

Multi-stage build; `CGO_ENABLED=0`, `-trimpath`, stripped static binary; runtime is `gcr.io/distroless/static-debian12:nonroot` (no shell, non-root user, port 8080). The build context excludes `.env`, docs, packages and infrastructure files (`.dockerignore`).

## Verified

On 2026-12-15 the image was built, started, and answered `GET /v1/meta` (200) and an unknown route with an RFC 9457 `404`; starting it with `ORBITPAY_STELLAR_NETWORK=pubnet` exited with code 1 and a clear message. The compose file passes `docker compose config`. The PostgreSQL and Redis services were **not started** in that check.

## Not provided (by design)

No production compose file, no registry push, no deployment workflow. See [deployment](../architecture/deployment.md).
