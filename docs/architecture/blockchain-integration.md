# Blockchain integration architecture

Status: **Proposed** ([ADR-0010](../decisions/0010-stellar-integration-strategy.md), [ADR-0011](../decisions/0011-interoperability-strategy.md)).

## Principle: isolate the chain

Domain code never imports a blockchain SDK. Each network sits behind a port, implemented by one adapter, so adding a network means adding an adapter and a capability entry, not touching the core.

```text
payment-engine / settlement ──▶ ChainClient (port) ◀── adapters/stellar ──▶ stellar/go rpcclient ──▶ Soroban RPC
interoperability            ──▶ BridgeAdapter (port) ◀── adapters/cctp | adapters/layerzero
```

## `ChainClient` responsibilities (illustrative)

| Operation | Notes |
|---|---|
| `Describe()` | Network id (CAIP-2), passphrase, supported assets, finality semantics |
| `Prepare(intent)` | Build an **unsigned** transaction and simulate it; return the payload and what must be signed |
| `Submit(signed)` | Submit; never retried blindly: ambiguous failures lead to a read-by-hash first |
| `Get(hash)` | Result by hash: not found, pending, success, failed; raw result kept as evidence |
| `Finality(ref)` | Whether the result is final for this network (a read, not a guess) |
| `Balance(account, asset)` | For pre-checks only; **never** a settlement proof |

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
| `ChainClient` contract | Shared conformance suite against a mock chain |
| `adapters/stellar` | Recorded fixtures; hostile and malformed RPC responses; timeout and ambiguous-submit cases |
| Integration | Real Stellar **testnet** behind an opt-in flag, never on every PR |
| End to end | Mock chain in CI; testnet run recorded as evidence for the milestone |

No test spends real funds. Testnet accounts are created by the test harness at run time; no key is committed.

## What is intentionally missing

No custom Soroban contract exists or is planned for the MVP. See the [Soroban assessment](../integrations/soroban.md) for the conditions under which one would be justified.
