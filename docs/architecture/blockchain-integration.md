# Blockchain integration architecture

Status: **Proposed** ([ADR-0010](../decisions/0010-stellar-integration-strategy.md), [ADR-0011](../decisions/0011-interoperability-strategy.md)).

## Principle: isolate the chain

Domain code never imports a blockchain SDK. Each network sits behind a port, implemented by one adapter, so adding a network means adding an adapter and a capability entry, not touching the core.

```text
payment-engine / settlement ──▶ ChainClient (port) ◀── adapters/stellar ──▶ go-stellar-sdk rpcclient ──▶ Soroban RPC
interoperability            ──▶ BridgeAdapter (port) ◀── adapters/cctp | adapters/layerzero
```

## `ChainClient`: the port (implemented, E03-02)

The port is the `Client` interface in [`services/payment-engine/chain`](../../services/payment-engine/chain/chain.go). It imports the kernel and nothing else; an adapter's SDK stays in the adapter.

| Operation | Contract |
|---|---|
| `Describe(ctx)` | Network id (CAIP-2), the assets it carries, and when a result is final (`Finality.Confirmations`: ledgers that must close after the including one; zero on Stellar) |
| `Prepare(ctx, req)` | Builds an **unsigned** transaction and simulates it. Returns the payload, its hash, who must sign (`SigningRequirement`: whole transaction or an authorization entry) and the last ledger in which it is valid. A payment the network would refuse is `ErrSimulationFailed`, never a payload |
| `Submit(ctx, signed)` | Returns the transaction's hash, known from the payload even when the outcome is not. `ErrRejected`: definitively not accepted. `ErrAmbiguous` (an `*AmbiguousError` carrying the hash; it matches no other sentinel, whatever its cause, so a caller that checks `ErrUnavailable` first cannot mistake it for a failure that is safe to rebuild): it may or may not be on the chain, so the next step is `Get`. Submitting the same transaction twice is one transaction |
| `Get(ctx, hash)` | `not_found`, `pending`, `succeeded` or `failed`, plus the chain's own account of the payment (source, payee, amount, reference), the ledger and the raw result kept as evidence. Unknown hash is a status, not an error. `not_found` proves nothing until the validity window has passed |
| `Finality(ctx, hash)` | Whether the result is final, from the network: false for pending and unknown |
| `Balance(ctx, account, asset)` | For pre-checks only; **never** a settlement proof |

What a chain reports is evidence, not a verdict: `Get` returns the facts so the caller matches them to the intent (E03-06). Failures are sentinels (`ErrUnavailable`, `ErrAmbiguous`, `ErrRejected`, `ErrSimulationFailed`, `ErrInvalidRequest`, `ErrUnsupportedAsset`, `ErrAccountNotFound`) whose text never repeats provider output.

### Mock chain and fault injection

`chain/mockchain` is an in-memory `Client` for tests: accounts, balances, a ledger that closes when the test calls `Close()`, a faucet (`Fund`) and a signature the mock itself checks (`Sign`; no key exists anywhere). Faults are injected per operation, in order, for a number of calls (`Inject(op, Fault{...})`):

| Fault | What happens |
|---|---|
| `Delay` | The call takes longer; if the caller's context ends first, nothing was handled |
| `Drop` | The request is lost; `ErrUnavailable`, or `ErrAmbiguous` for `Submit` (a lost request and a lost answer look the same to the sender) |
| `LoseResponse` | The chain handles the request and the answer is lost. On `Submit`: the **ambiguous submission**, where the transaction is on the chain and the caller is told nothing |
| `Duplicate` | The request is delivered twice; harmless by contract (a second `Submit` is the same transaction) |
| `WrongResult` | The chain lies: another amount or payee, success for what never existed, final too early, a balance that is not the balance, a prepared transaction that is not what was asked |

`Handled(op)` and `Calls(op)` tell a test whether a request reached the chain.

### Conformance suite

`chain/conformance.Run` is the suite every implementation must pass: the mock now, `adapters/stellar` against recorded fixtures and then the opt-in testnet run later. It exercises the contract above (description, balances, invalid and unsupported requests, a failed simulation, the shape of a prepared transaction, rejection of an unsigned or garbled submission, a full payment reported back with its facts, one transaction when submitted twice, unknown hashes, cancelled contexts). An implementation supplies a `Harness`: its client, a way to make a funded account, a well-formed address that has never existed, a test signer and a way to wait for ledgers to close.

## Stellar specifics that shape the design

Facts below come from the official documentation fetched on 2026-12-15 unless marked *general knowledge*.

- **Two token worlds.** Classic assets and Soroban token contracts. The Stellar Asset Contract (SAC) exposes a classic asset through the SEP-41 token interface. x402's Stellar scheme covers SEP-41 contract tokens only.
- **Auth entries.** A Soroban invocation carries authorization entries. x402 and MPP (pull mode) have the **payer sign auth entries**, not the whole transaction; someone else builds, signs as source and submits. OrbitPay's `Signer` port must therefore support "sign these authorization entries" as well as "sign this transaction".
- **Fees and sources.** The transaction source pays the fee and consumes its own sequence number. In facilitator or server-submitted flows that is not the payer. In payer-submitted flows OrbitPay must not manage the payer's sequence number (non-custodial); it prepares against the account's current state and lets the signer submit.
- **One host-function operation per transaction.** A Soroban transaction can hold only one `InvokeHostFunction` operation, so a flow like CCTP's allowance-then-burn is two transactions unless a wrapper contract exists (official Stellar CCTP page).
- **Precision.** 7 decimals for Stellar assets such as USDC, versus 6 in CCTP messages.
- **Finality.** A closed ledger is final (*general knowledge*); verify the result by hash and match it to the intent.
- **Testnet and mainnet** differ by network passphrase and RPC endpoint. The process accepts `testnet` only, enforced at start-up.

## Reliability

- Per-endpoint timeouts, bounded retries with jitter, and a circuit breaker around RPC calls.
- Ambiguity is resolved by reading by hash. A transaction that might have landed is never rebuilt as a new payment.
- Rate-limit and error responses from RPC providers are normalized, not leaked to clients.
- RPC endpoints come from configuration. Using more than one provider for **verification reads** is a hardening task (a single compromised or wrong RPC could mislead settlement).

## Testing strategy per layer

| Layer | Test |
|---|---|
| `ChainClient` contract | Shared conformance suite (`chain/conformance`), run against the mock chain today |
| `adapters/stellar` | Recorded fixtures; hostile and malformed RPC responses; timeout and ambiguous-submit cases |
| Integration | Real Stellar **testnet** behind an opt-in flag, never on every PR |
| End to end | Mock chain in CI; testnet run recorded as evidence for the milestone |

No test spends real funds. Testnet accounts are created by the test harness at run time; no key is committed.

## What is intentionally missing

No custom Soroban contract exists or is planned for the MVP. See the [Soroban assessment](../integrations/soroban.md) for the conditions under which one would be justified.
