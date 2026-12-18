# Blockchain integration architecture

Status: **Proposed** ([ADR-0010](../decisions/0010-stellar-integration-strategy.md), [ADR-0011](../decisions/0011-interoperability-strategy.md)).

## Principle: isolate the chain

Domain code never imports a blockchain SDK. Each network sits behind a port, implemented by one adapter, so adding a network means adding an adapter and a capability entry, not touching the core.

```text
payment-engine / settlement ──▶ ChainClient (port) ◀── adapters/stellar ──▶ JSON-RPC over HTTP (go-stellar-sdk types) ──▶ Soroban RPC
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

## The Stellar adapter: prepare and simulate (E03-03)

`adapters/stellar` implements `Describe`, `Prepare`, `Submit`, `Get` and `Finality` of the port today; `Balance` follows in E03-09 (balances and pre-checks), so the adapter does not yet satisfy `chain.Client` and the conformance suite cannot run on it. It is the only package that imports the Stellar SDK (a depguard rule and a test keep it so), and it imports neither the SDK's key package nor any signing call: what it returns can carry no secret.

- **Testnet only.** `New` refuses a passphrase that is not the testnet's and an endpoint whose address looks like mainnet, carries credentials, or is plain http to a remote host, all before any call; it then asks the endpoint for its passphrase and refuses (`ErrNotTestnet`) one that answers with another. The API process does not connect: it uses only the adapter's asset table and address check.
- **What a payment is.** One `InvokeHostFunction` that calls `transfer(from = source, to = payee, amount)` on the asset's Stellar Asset Contract. Lumens go through the native asset's contract, `CDLZFC3S…GCYSC`, and testnet USDC through `CBIELTK6…DAMA` (derived from the asset and the passphrase, and equal to the contracts read on the testnet in Gate S). Both have 7 decimals. A classic payment operation is not used: `simulateTransaction` rejects it.
- **Checks before any call.** Address (plain upper-case `G…` ed25519 account with a valid checksum; muxed, contract, seed, lower-case and the all-zero account are refused, and an error never repeats its input), network, asset (network, id and decimals must match the table), a positive amount, source different from payee, and no reference.
- **No reference.** A Soroban transaction cannot carry a memo (the testnet answers "Soroban transactions do not support memos"), so a request with a `Reference` is refused with `ErrInvalidRequest` instead of dropping it. A payment's identity is its hash, which the engine records before submitting. Whether the port should say so in `Description` is for E03-10 (#67).
- **What is signed.** The result's `Payload` is the unsigned transaction envelope (XDR). A Stellar signature is ed25519 over the 32-byte hash that `Hash` spells in hex. `Requirements` names the source account for `SignTransaction`. The simulation's authorization entries are accepted only if they are source-account credentials for exactly this one `transfer`, with nothing authorized underneath; anything else is `ErrSimulationFailed`, so a hostile or wrong RPC cannot widen what the payer authorizes. A payer who is not the source needs address credentials and auth-entry signing (E03-07).
- **Fees and validity.** The inclusion fee is 1000 stroops, plus the simulated resource fee; a total above `MaxFee` (10,000,000 stroops, 1 XLM, by default) is `ErrSimulationFailed`. Validity is a ledger bound, `ValidUntil` ledgers after the latest one (60 by default, about five minutes; at most 720): `ValidUntil` is the last ledger the transaction can be included in. There is no time bound. The ledger, the account entry and the simulation are the RPC's word and are checked: a latest ledger of 0, or one whose window would not fit in 32 bits (it would wrap to "no bound at all"), an account entry for another account, and resource data that offers less than the simulated minimum are all refused. A call whose context has no deadline is cut off after 30 seconds.
- **Errors say nothing of the provider.** A simulation the network refuses (insufficient funds, no trustline) is `ErrSimulationFailed`, an unreachable or malformed answer `ErrUnavailable`, a source that does not exist `ErrAccountNotFound`; the texts are fixed. A cancelled or expired context ends the wait for the endpoint at once.
- **Recorded, not invented.** The answers in `adapters/stellar/testdata` were recorded from the real testnet by `record_test.go` (`go test -tags record`, with `ORBITPAY_RECORD=1`; throwaway keys, funded by friendbot) and trimmed to the fields `Prepare` reads. For the two scenarios that succeeded, the recorder signed the prepared transaction with the throwaway payer's key, submitted it and read it back: it landed within `ValidUntil` under the prepared hash. The USDC happy path was **not** run on the network (testnet USDC needs an outside faucet); its test uses a synthetic answer, labelled as such.
- **Observed on the testnet.** A transfer of lumens to an account that does not exist yet simulates and succeeds, and creates the account. The adapter does not refuse it; the pre-checks (E03-09) and the engine decide whether a payment to an unfunded address is allowed.

### Submit (E03-05)

`Submit` takes the unsigned payload from `Prepare` and the signatures the signer produced, and says exactly one of three things: the network has the transaction (the hash is returned, and `Get` reads the result), the network definitively refused it (`ErrRejected`, after which a new attempt is safe), or nobody knows (`*AmbiguousError` with the hash, after which the caller reads the hash and never rebuilds).

- **Before anything is sent**: the payload must be an unsigned envelope, every signature must be a 64-byte ed25519 signature that verifies over the transaction hash by an account of the testnet, the transaction's source must be among the signers, and no account may sign twice. Otherwise `ErrRejected` and no call is made.
- **What the answers mean** (recorded on the testnet): `PENDING` and `DUPLICATE` mean the network has it. A transaction sent again after it was applied is answered `TRY_AGAIN_LATER`, which reads like "not now"; so any answer that settles nothing (`TRY_AGAIN_LATER`, no answer, a status or a hash that is not this transaction's) is followed by a read of the hash. Found: submitted, nothing more is sent. Not found: the same bytes are sent again, up to `SubmitAttempts` (default 3) with full-jitter pauses (250 ms doubling to 2 s), then `ErrAmbiguous`; if the read shows the window closed, the transaction expired untaken and the result is `ErrRejected` at once.
- **`ERROR`** carries a result code, and it is a rejection only with proof that the transaction can never land. A transaction that was applied is refused again as `TxBadSeq` or `TxTooLate` (core's answer; the testnet RPC actually answered `TRY_AGAIN_LATER` to the resubmission that was recorded, so that path is reasoned, not observed), and the RPC reads the ledgers a little behind the network, so "refused and not found" is not enough. The hash is read first; found means submitted. Not found is `ErrRejected` only when the RPC's own latest ledger (in the same answer) is past the transaction's last ledger, or the code says the transaction itself is malformed (`TxMalformed`, `TxMissingOperation`, `TxNotSupported`) and no earlier attempt is in doubt. Otherwise it is ambiguous until the window closes, and the caller reads the hash. A transaction with no last ledger is refused before sending, because for it that proof can never exist. Recorded on the testnet: `TxTooLate` after the window closed (rejected) and `TxBadSeq` for a transaction that shares a sequence number with one that landed (ambiguous while its window is open). The code is taken from the XDR's enum, never from provider text. The latest ledger is the RPC's word: a single wrong RPC could still say a window closed (threat T-07, an accepted MVP risk).
- **Contexts**: a context that has ended before anything is sent is returned as itself. One that ends after a send was attempted is ambiguous, with the hash and without the context's error (an `AmbiguousError` never matches `ErrUnavailable` or a context error, so a caller that tests those first cannot take it for something it may rebuild after).
- **Evidence**: `Config.OnSubmit` receives the network's answer to every attempt (status, hash, latest ledger, error result, bounded in size, no signature, no key). The adapter keeps nothing itself; the settlement module (E10-01) is where the caller stores it.
- **The RPC client** is the adapter's own small JSON-RPC client over `net/http`, with the SDK's protocol types. The SDK's client was dropped because one call that hangs holds up every later call on it until the HTTP timeout (seen while testing the timeout case), which is exactly when `Submit` must read a hash. A call whose context has no deadline is cut off after 30 s, a `null` result is not an answer, and redirects are not followed (the signed transaction goes to the configured endpoint only; a caller's `HTTPClient` is copied, not changed).

### Read by hash (E03-06)

`Get` reads a transaction from the RPC (`getTransaction`) and reports what the chain recorded together with the facts the verifier matches to the intent (T-07). `Finality` is the same read, answered as a position: a transaction in a closed ledger is final, whether it succeeded or failed, and one that is not found is not.

- **What is trusted, and for what.** The envelope in the answer is hashed here and must hash to the hash asked for, so the facts (payer, payee, asset, amount) cannot be altered by the RPC: they come from the bytes that were signed. The status is the RPC's word, checked against the result XDR it sends (a `SUCCESS` with a failing result, or the reverse, is `ErrUnavailable`), and a ledger of zero, or more than one past the latest one (the RPC ingests one ledger at a time, so one ahead is a read between two; this is reasoned from how an RPC works, not observed), is refused. `Finality` rests on the same checks, not on the RPC saying so. A lying RPC is still possible; reading through a second one is E03-11.
- **Facts only for what this adapter can vouch for**: one operation, a `transfer` of an asset the adapter carries, between plain accounts, an amount above zero that fits in int64, no memo. The payer is the account the transfer debits, which is not necessarily the transaction's source (the source pays the fee). Anything else (two operations, a classic payment, a memo, an unknown contract, a contract as payee, a fee bump) is still reported, with its status, ledger and raw answer, but with a zero `Source`, `Payee` and `Amount`, which no intent matches. A failed transaction reports what it tried, with `Status` failed.
- **Reason** of a failure is the XDR's own enums, never provider text: `TxFailed/ResourceLimitExceeded` is the real one recorded for a payment whose declared resources were too small.
- **States.** `not_found`, `succeeded`, `failed`. The RPC does not list pending transactions, so `pending` is never returned: a transaction that was accepted and is not in a ledger yet reads as not found, and `Get` does not call it lost (`Submit`'s window rule decides that).
- **Evidence.** `Raw` is the answer as the network gave it (status, hash, ledger, latest ledger, close time, and the envelope, result and meta XDR), sorted so the same answer is the same bytes. An XDR string over 16 KiB is kept as its SHA-256 digest and size instead.
- **Recorded on the testnet** (`record_get_test.go`): a payment that succeeded, one that was included and failed (declared resources of one instruction), and a hash nobody sent.
- **Not covered.** The facts are read from the envelope, not cross-checked against the contract events in the meta. A successful `transfer` of a Stellar Asset Contract either moves the funds or fails the transaction, so the envelope plus a success is what the check needs; the events would only add a second reading from the same RPC.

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
