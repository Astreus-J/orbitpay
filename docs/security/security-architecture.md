# Security architecture

Status: **Proposed**. Controls listed as "implemented" exist in code today; everything else is a design commitment tracked in EPIC-14 and the other epics.

## Security goals

1. OrbitPay can never move a user's funds on its own. (Non-custodial.)
2. A payment only proceeds when deterministic rules allow it, and the reasoning is reproducible.
3. A payment is reported settled only when evidence supports it.
4. Compromise of OrbitPay (API, database, logs, CI) must not, by itself, drain a user.
5. Every decision and state change is attributable and tamper-evident.

## Trust boundaries

```text
[ user / agent process + Signer ]   holds keys           ── trusted for its own funds only
        │ SDK (signing logic runs here)
        ▼
[ OrbitPay API ]                    no keys              ── authenticates, authorizes, decides, records
        │
        ├─ PostgreSQL / Redis       internal, authenticated
        ▼
[ Stellar RPC · facilitators · resource servers · attestation APIs · other chains ]  ── untrusted until verified
```

Everything crossing the bottom boundary is untrusted input: demands, settlement claims, RPC responses, attestations.

## Key and secret handling

| Item | Rule |
|---|---|
| User signing keys and seeds | **Never** reach the OrbitPay backend, its database, logs, or CI. Signing runs through a `Signer` the user controls (agent-local key, wallet, or an explicitly authorized wallet service). |
| Test keys | Created at run time by test harnesses on testnet only, never committed. `.gitignore` excludes key material patterns; CI never has signing secrets. The only implementation of the `Signer` port in the repository is `signer/signertest`: it generates its key in memory and keeps it in a closure (so not even reflection-based printing of a struct that holds the signer can show it), has no way to be given a key, shows only its address when printed, logged or encoded, imports nothing that writes to disk, a network or a log and calls nothing that prints (a test checks both), refuses everything but `stellar:testnet` and any payload that names another network, carries another network's passphrase or hash, or uses mainnet wording (a text guard that fails closed, not a parser: the request's `Network` is what decides), and cannot be imported by production code (lint rule plus a test, both anchored to the exact package directory). |
| API credentials | Generated with a cryptographically secure source, shown once, stored hashed, never accepted in URLs, never logged. |
| Receipt signing key (if adopted) | An OrbitPay attestation key that holds no funds; custody and rotation designed in ADR-0009 before use. |
| Infrastructure secrets | Provided by the platform secret store; file-based secrets preferred; never in images or the repository. |
| Logs | Redaction by construction: the access log records method, path, status and request id only (tested against query-string and header leaks). |

If the project ever offers a managed signer, it becomes a separate, separately audited component with its own ADR. It is not part of the MVP.

## Authorization of payments: three enforcement levels

The Policy Engine produces a decision. The hard question is what stops a caller from signing anyway. Honest levels, weakest to strongest:

| Level | Mechanism | Protects against | Does **not** protect against | Status |
|---|---|---|---|---|
| **A. Advisory / SDK-enforced** | The SDK requests a decision first and refuses to build or sign without `APPROVE`. | Honest mistakes, runaway agents using the SDK correctly, prompt-injected agents that go through the SDK | An agent or developer that bypasses the SDK and signs directly with the same key | **MVP default.** Must be documented to users as a guardrail, not a control. |
| **B. Signer-gated** | The decision is a signed, short-lived token bound to the exact payload digest. A signer integration verifies it before signing. | A compromised agent process that cannot reach the key, if the key is held by a separate signer | A compromised signer or a signer that does not verify | Post-MVP design (EPIC-06 spike, ADR-0007). |
| **C. On-chain** | A Soroban smart account (custom account contract) enforces limits at signature validation time. | Anyone holding a signing key but not the policy | Bugs in the contract; needs audit; wallet support | **Future**, justification path for a custom contract ([Soroban assessment](../integrations/soroban.md)). |

The product must never claim more than the level it ships. This is why the principle reads "The Policy Engine authorizes or rejects payment operations according to deterministic rules. It must not replace cryptographic wallet security."

## Authentication and authorization

Covered in [API architecture](../architecture/api.md): per-agent scoped credentials, ownership checks on every resource, separate approver scope, audit of credential use. Authorization failures return `404` rather than `403` for resources the caller must not know exist (decision to confirm in EPIC-14).

## Integrity of financial state

- **State machine.** Transitions go through one table, tested for illegal moves (implemented).
- **No double execution.** Idempotency keys plus a per-intent database lock; execution is a compare-and-set on state. Ambiguous submits are resolved by reading by hash.
- **Replay.** Auth entries carry ledger-based expirations and are bound to a specific transfer; the verifier rejects payloads that do not match the intent; intents expire; used nonces/hashes are recorded.
- **Audit log.** Append-only table with a hash chain over events; verified by a periodic job and on export. Tampering is detectable, not preventable by a database superuser.
- **Verification independence.** Settlement reads chain state itself; an adapter's or facilitator's "success" is a claim.
- **Money arithmetic.** Integers in smallest units; precision conversions are explicit and tested.

## Input and protocol hardening

Strict decoding with size limits on every external input; allowlisted destinations for outbound calls; pinned facilitator and RPC hosts from configuration; no redirects across hosts for payment endpoints; timeouts everywhere. Details in [protocol adapters](../architecture/protocol-adapters.md).

## Supply chain and CI

- GitHub Actions are pinned to commit SHAs; Dependabot proposes updates; lockfiles are committed (`package-lock.json`, `go.sum`).
- CI uses read-only `contents` permission and has no deployment or signing credentials.
- Third-party code without a declared license is not copied (the MPP Stellar SDK today).
- Dependency and secret scanning (for example `govulncheck`, `npm audit`, secret scanning with push protection) are tasks in EPIC-14; GitHub's own secret scanning is enabled where the plan allows.

## Residual risks accepted for the MVP

- Level A enforcement only.
- Single-RPC verification reads unless the hardening task lands.
- No external audit. The product is testnet-only and says so everywhere.

Threats, mitigations and the tests that must exist: [threat-model.md](threat-model.md).
