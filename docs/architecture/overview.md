# System architecture overview

Status: **Proposed** foundation architecture. Decisions are recorded in [docs/decisions](../decisions/README.md); anything not yet validated by a gate or a test is labeled as such.

## Shape

OrbitPay is a **modular monolith** written in Go: one deployable process, several modules with explicit boundaries, and adapters isolating every external system. A TypeScript SDK and an MCP server are separate clients of the HTTP API.

```text
┌──────────────────────────────────────────────────────────────────────────┐
│ Clients:  TypeScript SDK · MCP server · direct REST                       │
└───────────────────────────────┬──────────────────────────────────────────┘
                                │ HTTPS, /v1, RFC 9457 errors
┌───────────────────────────────▼──────────────────────────────────────────┐
│ apps/api  (composition root)                                              │
│   authN/Z · validation · idempotency · rate limits · wiring               │
└───┬───────────────┬──────────────────┬────────────────┬──────────────────┘
    │               │                  │                │
┌───▼────────┐ ┌────▼───────┐ ┌────────▼────────┐ ┌─────▼──────────────┐
│ payment-   │ │ policy-    │ │ interoperability │ │ settlement         │
│ engine     │ │ engine     │ │                  │ │ (verification)     │
│ intents,   │ │ pure       │ │ route quotes,    │ │ evidence, receipts │
│ lifecycle  │ │ evaluator  │ │ transfer track   │ │ audit history      │
└───┬────────┘ └────────────┘ └────────┬─────────┘ └─────▲──────────────┘
    │ ports (interfaces defined by the services)         │
┌───▼───────────────────────────────────────────────────┴──────────────────┐
│ adapters:  stellar · x402 · mpp · cctp · layerzero   (each independent)    │
└───────────────────────────────┬──────────────────────────────────────────┘
                                │
              Stellar RPC · facilitators · attestation APIs · other chains

State: PostgreSQL (source of truth)        Redis (cache, rate limits, jobs)
```

## Components and responsibilities

| Component | Responsibility | Must **not** |
|---|---|---|
| `apps/api` | HTTP surface, authentication, request validation, idempotency keys, composing modules | contain business rules |
| `services/payment-engine` | Payment intents and their lifecycle; orchestrates authorize → execute → track | know protocol wire formats or chain SDKs |
| `services/policy-engine` | Deterministic authorization: `APPROVE` / `REVIEW` / `BLOCK` with reasons; policy versions; audit of decisions | do I/O during evaluation; call adapters; use a model |
| `services/interoperability` | Route discovery and evaluation, cross-chain transfer orchestration, normalized cross-chain status | embed CCTP/LayerZero specifics (those are adapters) |
| `services/settlement` | Collect evidence, verify confirmations independently, produce receipts and the audit trail | trust an adapter's claim without checking evidence |
| `adapters/stellar` | Talk to Stellar (RPC), simulate/submit/observe transactions | hold or request private keys |
| `adapters/x402`, `adapters/mpp` | Normalize protocol demands and settlements into the internal model | decide authorization |
| `adapters/cctp`, `adapters/layerzero` | Cross-chain transfer mechanics for their protocol, behind feasibility gates | exist before their gate passes |
| `packages/sdk-typescript` | Typed client; the buyer-side signing logic that must run next to the key | send private keys to the API |
| `packages/mcp-server` | Expose OrbitPay operations as MCP tools | add business logic |
| `apps/explorer` | Read-only visibility of payments and receipts | write state |
| `contracts/soroban` | On-chain components, **only if a justification in the Soroban assessment is accepted** | exist at MVP |

Detailed boundaries and dependency rules: [modules.md](modules.md).

## Key properties and where they are enforced

| Property | Mechanism |
|---|---|
| Non-custodial | No key material in the backend; a `Signer` port implemented outside OrbitPay ([ADR-0005](../decisions/0005-non-custodial-architecture.md)) |
| Deterministic authorization | Pure policy evaluator, versioned policies, decision records with an input digest ([ADR-0007](../decisions/0007-policy-engine-design.md)) |
| Verifiable settlement | Explicit state machine in code and tests; `VERIFIED` requires evidence ([ADR-0009](../decisions/0009-settlement-verification-model.md)) |
| Replaceable networks and protocols | Adapters behind ports; contract tests per adapter ([ADR-0008](../decisions/0008-protocol-adapter-design.md)) |
| No double execution | Idempotency keys at the API and per-intent execution lock in the database |
| Observability | Structured JSON logs, request IDs on every response and log line |

## What is not decided

- How strongly a policy decision is enforced against a signer: advisory, signer-gated, or on-chain. See ADR-0007 and the [security architecture](../security/security-architecture.md).
- Where protocol-specific buyer logic for x402 and MPP on Stellar lives (SDK versus a Go implementation). See ADR-0008.
- Whether CCTP and LayerZero pass their feasibility gates. See [integrations](../integrations/README.md).
- Receipt signing key custody. See ADR-0009.
