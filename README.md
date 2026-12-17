# OrbitPay

**Open-source financial infrastructure for autonomous agents.**

OrbitPay is an API-first, modular payment layer that lets AI agents and applications **discover** what they can pay with, get a payment **authorized** by deterministic rules, **execute** it across supported networks and protocols, and **verify** that it actually settled.

Stellar is the first supported ecosystem. Networks and payment protocols plug in through independent adapters.

> **Status: foundation phase, pre-alpha.** The repository defines the architecture, the backlog and the development workflow. It does **not** move funds yet. Read [What exists today](#what-exists-today) before relying on anything.

## Why

Agents are starting to pay for APIs, data and compute (x402, the Machine Payments Protocol). Paying is easy to demo and hard to do safely:

- Who is allowed to spend, how much, where, and to whom?
- Did the money really arrive, or was a transaction only submitted?
- How does a payment cross networks without trusting a black box?

OrbitPay answers these with small, auditable, testable building blocks instead of an opaque agent-in-the-loop decision.

## Principles

- **Non-custodial by default.** OrbitPay never holds user funds or user private keys.
- **Deterministic authorization.** Spend decisions come from explicit rules, are reproducible and explained. A model never makes the final call.
- **Verifiable settlement.** A payment is *settled* only when evidence says so. "Submitted" is not "settled".
- **API-first, developer-first.** REST + OpenAPI, a TypeScript SDK, an MCP server.
- **Modular.** A modular monolith with clear boundaries; protocols and networks are adapters.
- **Security by design, open source.**

Details: [PROJECT.md](PROJECT.md).

## Five pillars

| Pillar | What it does | Where it lives |
|---|---|---|
| **Orbit SDK** | TypeScript client and MCP integration for apps and agents | `packages/sdk-typescript`, `packages/mcp-server` (planned) |
| **Protocol Adapters** | Normalize x402 and MPP into one internal payment model | `adapters/x402`, `adapters/mpp` (planned) |
| **Interoperability** | Discover routes and move value across networks (CCTP, LayerZero) behind feasibility gates | `services/interoperability`, `adapters/cctp`, `adapters/layerzero` (planned) |
| **Policy Engine** | Deterministic `APPROVE` / `REVIEW` / `BLOCK` decisions with explanations and audit history | `services/policy-engine` (planned) |
| **Settlement & Verification** | Explicit payment states, confirmation checks, receipts, evidence | `services/settlement`, `services/payment-engine/lifecycle` |

## Architecture at a glance

```text
 agent / app ──▶ SDK / MCP ──▶  API (REST, /v1)
                                  │
                      ┌───────────┼───────────────┐
                      ▼           ▼               ▼
               payment-engine  policy-engine  settlement
                      │                           ▲
                      ▼                           │ evidence
              interoperability ──▶ adapters ──────┘
                                   stellar · x402 · mpp · cctp · layerzero
                                      │
                         PostgreSQL (state)   Redis (cache, jobs)
```

A single Go binary hosts all modules. Modules talk through small interfaces; adapters isolate every blockchain and protocol. See [docs/architecture/overview.md](docs/architecture/overview.md).

## What exists today

| Item | State |
|---|---|
| Architecture docs, 15 ADRs, threat model | Written. Decisions marked *Proposed* are not final. |
| Integration assessments (Stellar, Soroban, x402, MPP, CCTP, LayerZero) | Written from official documentation. **Nothing was executed on a testnet yet.** See [docs/integrations](docs/integrations/README.md). |
| Go API skeleton (`/healthz`, `/v1/meta`, RFC 9457 errors) | Implemented and tested. |
| Payment lifecycle state machine | Implemented and tested ([`services/payment-engine/lifecycle`](services/payment-engine/lifecycle/state.go)). |
| Shared kernel: `Money` (integer, no floats, explicit precision conversion), `Asset`, `Network`, IDs, `Clock` | Implemented and tested ([`services/kernel`](services/kernel/money.go)). |
| `PaymentIntent` aggregate and creation use case (validation, ports) | Implemented and tested with test doubles ([`services/payment-engine`](services/payment-engine/intent.go)). No persistence or API yet. |
| TypeScript client for `/v1/meta` | Implemented and tested. |
| CI, issue templates, backlog | Configured. Backlog lives in GitHub Issues. |
| Payments, policies, protocol adapters, interoperability, settlement | **Not implemented.** Planned in the backlog. |

## Quick start

Requirements: Go 1.26+, Node.js 22+ (24 recommended), Docker (optional).

```bash
git clone https://github.com/Astreus-J/orbitpay.git && cd orbitpay
```

```bash
go run ./apps/api
```

In another terminal:

```bash
curl -s localhost:8080/v1/meta
```

Run everything the CI runs:

```bash
go vet ./... && go test ./... -race && go run ./scripts/docscheck
```

```bash
npm ci && npm run lint && npm run typecheck && npm test && npm run build
```

The process only accepts `ORBITPAY_STELLAR_NETWORK=testnet`; it refuses anything else at start-up. More: [docs/development/local-setup.md](docs/development/local-setup.md).

## Repository map

| Path | Purpose |
|---|---|
| `apps/api` | HTTP API process and composition root; OpenAPI contract in `apps/api/openapi` |
| `services/` | Domain modules (Go packages): payment engine, policy engine, interoperability, settlement |
| `adapters/` | Infrastructure adapters for chains and protocols (added as each passes its gate) |
| `packages/` | TypeScript packages (SDK now; MCP server and shared types later) |
| `infrastructure/` | Dockerfile and local development stack |
| `docs/` | Architecture, decisions (ADRs), security, integrations, development, planning |
| `scripts/` | Repository tooling (`docscheck`) |
| `.github/` | CI, issue and PR templates, Dependabot |

Directories appear when the first real code for them exists; there are no empty placeholders.

## Documentation

- [PROJECT.md](PROJECT.md) · [ROADMAP.md](ROADMAP.md) · [CONTRIBUTING.md](CONTRIBUTING.md) · [SECURITY.md](SECURITY.md)
- [Architecture](docs/architecture/overview.md) · [Decisions (ADRs)](docs/decisions/README.md) · [Security](docs/security/security-architecture.md) · [Integrations](docs/integrations/README.md) · [Development](docs/development/workflow.md) · [Backlog](docs/planning/backlog.md)

## Security

Do not report vulnerabilities in public issues. See [SECURITY.md](SECURITY.md). Never commit keys, seeds or tokens.

## License

[Apache License 2.0](LICENSE). Rationale: [ADR-0012](docs/decisions/0012-license.md).
