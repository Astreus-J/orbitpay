# Environment configuration

Configuration is read from environment variables at start-up and **validated eagerly**: an invalid value stops the process with a message naming every bad variable ([`config.go`](../../apps/api/internal/config/config.go)).

## Variables (API process)

| Variable | Default | Description |
|---|---|---|
| `ORBITPAY_HTTP_ADDR` | `:8080` | Listen address. |
| `ORBITPAY_STELLAR_NETWORK` | `testnet` | Stellar network. **Only `testnet` is accepted**; any other value, including mainnet names, makes the process exit with an error. |
| `ORBITPAY_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `ORBITPAY_SHUTDOWN_TIMEOUT` | `15s` | Graceful-shutdown budget; must be positive. |

A blank or whitespace-only value counts as unset.

## Variables (local compose stack only)

`ORBITPAY_DB_PASSWORD` (required), `ORBITPAY_DB_PORT`, `ORBITPAY_REDIS_PORT`, `ORBITPAY_API_PORT`. See [`.env.example`](../../.env.example).

## Planned variables

Database URL, Redis URL, Stellar RPC URL, facilitator URL and API key, attestation service URL, credential hashing secret. Each arrives with its issue, with a `*_FILE` variant for file-based secrets.

## Rules

1. `.env` is git-ignored. `.env.example` contains **names and harmless defaults only**.
2. **Never** place private keys, seed phrases, production credentials or real API keys in any environment file, image, log, issue or test.
3. Secrets come from the platform's secret mechanism in any shared environment; prefer files over plain variables.
4. The process does not print its configuration. `GET /v1/meta` exposes only the build version, API version and network name.
5. A new variable must be documented here and covered by a config test in the same PR.
6. Mainnet enablement is **not** a configuration change: it is a security-reviewed decision that changes the code.
