# Local development setup

Everything here is testnet and local only. You never need, and must not use, real funds or real keys.

## Requirements

| Tool | Version | Notes |
|---|---|---|
| Go | 1.26 or newer (see `go.mod`) | |
| Node.js | 22 or newer; 24 recommended (`.node-version`) | npm is used; a lockfile is committed |
| Docker + Compose | recent | Optional: for PostgreSQL, Redis and the image build |
| golangci-lint | v2.16.0 (the version CI pins) | Optional locally: `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0` |
| git, gh | recent | |

## First run

```bash
git clone https://github.com/Astreus-J/orbitpay.git && cd orbitpay
```

```bash
cp .env.example .env
```

Edit `.env` and set a throwaway `ORBITPAY_DB_PASSWORD`. `.env` is git-ignored; never put a real key in it.

Run the API (it needs no database yet):

```bash
go run ./apps/api
```

```bash
curl -s localhost:8080/healthz && curl -s localhost:8080/v1/meta
```

The API reads `ORBITPAY_*` variables from the process environment (it does not parse `.env` itself). To run it with your `.env`:

```bash
set -a; . ./.env; set +a; go run ./apps/api
```

## Local services (PostgreSQL, Redis)

```bash
docker compose --env-file .env -f infrastructure/development/docker-compose.yml up -d
```

Both bind to `127.0.0.1` only. Add `--profile api --build` to also run the API container. Stop with `down`, and `down -v` to delete the database volume.

The API never changes the schema. Apply migrations explicitly (there are none yet; the first arrives with E02-03):

```bash
scripts/migrate.sh up
```

Details and the recovery steps are in [migrations.md](migrations.md).

## Test everything

```bash
gofmt -l . && go vet ./... && go test ./... -race -count=1
```

```bash
golangci-lint run ./...
```

```bash
npm ci && npm run lint && npm run typecheck && npm test && npm run build
```

```bash
go run ./scripts/docscheck
```

## Editor

`.editorconfig` is provided. Go files are formatted with `gofmt`/`goimports` (the linter checks both).

## Troubleshooting

| Symptom | Cause |
|---|---|
| `invalid configuration: ORBITPAY_STELLAR_NETWORK=... is not allowed` | Only `testnet` is accepted by design. |
| `docker compose` says `set ORBITPAY_DB_PASSWORD in .env` | Pass `--env-file .env` and set the variable. |
| Port already in use | Change `ORBITPAY_API_PORT`, `ORBITPAY_DB_PORT` or `ORBITPAY_REDIS_PORT` in `.env`. |
