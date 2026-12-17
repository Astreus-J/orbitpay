# ADR-0002: Go for the core backend

- **Date:** 2026-12-15
- **Origin:** project brief (preferred core backend technology)

## Status

Accepted. One consequence is flagged below as an open item: Go ecosystem coverage for x402 and MPP on Stellar.

## Context

The backend is a long-running, concurrent, network-heavy service that must be simple to operate and easy to test. The Stellar project maintains a Go SDK (`github.com/stellar/go-stellar-sdk`, Apache-2.0, including an `rpcclient` package for Soroban RPC; it replaces the deprecated `github.com/stellar/go`, see [ADR-0010](0010-stellar-integration-strategy.md)), verified on GitHub on 2026-12-15 and used on testnet on 2026-12-17.

Gaps found while assessing integrations (2026-12-15):

- The official x402 Go SDK has `casper`, `evm` and `svm` mechanisms and **no Stellar mechanism**. The Stellar mechanism exists in TypeScript.
- The Stellar MPP SDK is TypeScript only, and its repository declares no license.

## Decision

Use Go for the core backend: the API, the modules under `services/`, and the Go adapters. Target the current stable Go release (`go.mod`), `net/http` and `log/slog` from the standard library where they suffice, and add dependencies deliberately.

Protocol logic that must live next to the user's key (buyer-side signing) is not forced into Go; see [ADR-0008](0008-protocol-adapter-design.md).

## Alternatives considered

- **TypeScript end to end.** Best Stellar and x402/MPP SDK coverage and one language for backend and SDK. Rejected because the brief prefers Go and a typed, small-binary service suits the core; the SDK stays TypeScript regardless.
- **Rust.** Strong guarantees and natural for Soroban contracts, slower iteration for an API-centric service. Reserved for contracts if any are ever justified.
- **Go for the core with a TypeScript sidecar for protocol libraries.** Adds a second runtime to deploy. Kept as a fallback if reimplementing a protocol check in Go proves costly.

## Consequences

- Fast builds, single static binary, simple containers (see the Dockerfile).
- Where only a TypeScript implementation exists, OrbitPay either places that logic in the SDK, reimplements from the specification in Go, or uses a sidecar. Each is a task with a spike, not an assumption.
- Lint and boundary rules are enforced with golangci-lint (`.golangci.yml`).
