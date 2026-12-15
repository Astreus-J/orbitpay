# ADR-0003: TypeScript for the developer SDK

- **Date:** 2026-12-15
- **Origin:** project brief (preferred SDK technology; MCP integration)

## Status

Accepted. The package name, registry and publication are **not** decided: `@orbitpay/sdk` is a working name and the package is `private`.

## Context

Agent frameworks and MCP servers are predominantly TypeScript. The official x402 and MPP libraries for Stellar are TypeScript. Buyer-side signing must run in the agent's own process, near the key.

## Decision

Provide a TypeScript SDK (`packages/sdk-typescript`) as the primary developer interface, ESM, strict TypeScript, tested with Vitest, linted with ESLint (`typescript-eslint` strict). Types for API payloads are generated from the OpenAPI contract once payment endpoints exist, so the SDK cannot drift from the API.

An MCP server (`packages/mcp-server`) is built on the SDK, not on private backend access.

## Alternatives considered

- **Hand-written types.** Quick but drifts. Used only for the current single endpoint.
- **Go SDK first.** Does not serve the agent ecosystem or the official Stellar x402 client.
- **Python SDK.** Valuable for agent developers later; Future.

## Consequences

- One generated source of truth for types; contract tests catch drift.
- The SDK holds code that touches signing. It must never send key material to the API, and must be reviewed as security-sensitive.
- Publication (name, registry, versioning policy) is a backlog decision before any release.
