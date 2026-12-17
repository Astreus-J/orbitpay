# Module boundaries

Status: **Proposed**. The first rule below is already enforced by CI (`.golangci.yml`, `depguard`).

## Layout

One Go module (`github.com/Astreus-J/orbitpay`). Modules are packages, not services.

```text
apps/api/                         composition root (main, config, HTTP)
services/kernel/                  shared kernel: Money, Asset, Network, IDs, Clock (small, no I/O)
services/<module>/                public API of a module: types and ports (interfaces)
services/<module>/internal/...    implementation, invisible to other modules (compiler-enforced)
adapters/<name>/                  implements ports defined by services
```

`<module>` is one of `payment-engine`, `policy-engine`, `interoperability`, `settlement`, `access` ([ADR-0018](../decisions/0018-api-credentials.md): API credentials and their scopes).

## Dependency rules

```text
apps  ──▶  services  ◀──  adapters
              │
              └──▶ kernel
```

1. **Services never import `apps/` or `adapters/`.** They declare the ports they need; the composition root injects implementations. *Enforced by lint.*
2. **Adapters never import `apps/`.** They import service ports to implement them. *Enforced by lint.*
3. **A module uses another module only through its public package**, never `internal/`. *Enforced by the Go compiler.*
4. **No cycles between services.** If two modules need each other, a port or an event is missing. Example: `payment-engine` calls `policy-engine` and `settlement` through ports; `settlement` reports confirmations back to `payment-engine` through a port, not by importing it.
5. **`policy-engine` has no outbound dependencies except `kernel`.** It is a pure function over data. This is what makes decisions reproducible.
6. **Adapters do not import each other.** Cross-chain composition happens in `interoperability`.
7. **The kernel stays small.** If it grows beyond value types, something is being parked there.

## Port ownership

| Port | Defined by | Implemented by |
|---|---|---|
| `Signer` (request a signature for a prepared payload) | payment-engine, package `signer` | outside OrbitPay: local agent key, wallet integration (never in the API process); for tests only, `signer/signertest` (key generated at run time, testnet only) |
| `ChainClient` (simulate, submit, observe, finality) | payment-engine, package `chain` ([blockchain-integration.md](blockchain-integration.md)); test double `chain/mockchain` | `adapters/stellar` (prepare and simulate only so far: `Describe` and `Prepare`; `Submit`, `Get`, `Finality` and `Balance` arrive with E03-05, E03-06 and E03-09) |
| `ProtocolAdapter` (parse demand, build credential, parse settlement) | payment-engine | `adapters/x402`, `adapters/mpp` |
| `BridgeAdapter` (quote, initiate, track, normalize status) | interoperability | `adapters/cctp`, `adapters/layerzero` |
| `IntentStore` | payment-engine | `adapters/postgres` ([ADR-0017](../decisions/0017-postgresql-driver-and-store-placement.md)) |
| `access.Reader` (find a credential by id) | access | `adapters/postgres`, used by `apps/api` over a role that can only read |
| `access.Writer` (create and revoke a credential) | access | `adapters/postgres`, used by `apps/credctl` over the owner role |
| `PolicyStore`, `EvidenceStore`, `AuditLog` | their module | PostgreSQL implementation in `adapters/postgres`, same rule (not built yet) |
| `Clock`, `IDGenerator` | kernel | production and test implementations |

Interface definitions are illustrative until the issue that creates them lands; the rules above are what matter.

## Data ownership

Each module owns its tables and does not read another module's tables. The prefix is `core_` for the payment-engine (intents, idempotency keys, audit events: schema v1) and, by the same rule, one prefix per module for the others (`access_` for credentials, `policy_`, `interop_`, `settlement_`). The PostgreSQL code that reads and writes a module's tables lives in `adapters/postgres` and implements that module's port; no other module's code touches those tables. Cross-module data goes through ports. This keeps a future extraction into a service possible without making it a goal ([ADR-0001](../decisions/0001-modular-monolith.md)).

## Changing a boundary

A new port, a new dependency direction, or a new module requires an ADR and an update to this file in the same pull request.
