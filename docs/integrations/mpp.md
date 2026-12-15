# Machine Payments Protocol (MPP)

Assessment date: 2026-12-15. **Verification level:** official documentation and draft specification read; no SDK run, no demo exercised.

## Official documentation

- MPP on Stellar: <https://developers.stellar.org/docs/build/agentic-payments/mpp>
- Specifications index (core scheme, `Charge`, `Session`, per-method drafts including Stellar): <https://paymentauth.org/>
- Stellar charge draft (`draft-stellar-charge-00`): <https://paymentauth.org/draft-stellar-charge-00.txt>
- Official Stellar SDK `@stellar/mpp` (TypeScript): <https://github.com/stellar/stellar-mpp-sdk>

## Technical purpose in OrbitPay

Another way for an agent to pay per request over HTTP `402`. OrbitPay would normalize an MPP challenge into a `PaymentRequirement`, apply policy, and verify settlement. **MPP is not x402 with a different name** (see below).

## How it works on Stellar (from the documentation and draft)

- HTTP authentication-style exchange: the server answers with a `WWW-Authenticate` challenge in the `Payment` scheme; the client answers with an `Authorization: Payment` credential carrying the echoed challenge and a payload.
- Settlement uses **Soroban SAC token transfers** and, per the Stellar documentation, works **without an external facilitator**.
- **Charge** intent (one-time):
  - *Pull* (default): the client signs the Soroban authorization entries; the **server broadcasts** (optionally rebuilding the transaction with its own source account, so the client pays no network fee).
  - *Push*: the **client broadcasts** and sends a `hash` credential: the transaction hash plus a signature proving control of the paying account. Push must not be used when the challenge says the server pays the fee.
- **Session** intent: high-frequency payments over a **unidirectional payment channel** (the open-source `one-way-channel` Soroban contract). The funder deposits once, then signs cumulative off-chain commitments; the server closes the channel to settle.
- The SDK defaults to testnet with pubnet optional; a live demo and local demo server exist (per the Stellar docs).

## Supported networks and availability

Stellar testnet and mainnet (documented). The core specification covers many methods (Tempo, EVM, Solana, Stellar, Stripe, Lightning, and others are listed in the specification index); only Stellar is in OrbitPay's scope.

## Dependencies

An MPP-capable server or demo, `@stellar/mpp` and `mppx` for TypeScript clients, Stellar RPC, for sessions the channel contract.

## Limitations and risks

- The Stellar method is an **early draft** (`-00`); wire details can change.
- The official SDK is **TypeScript only** and its repository **declares no license**, so it cannot be copied or vendored into OrbitPay. A Go validator would be written **from the specification**.
- `session` introduces channel lifecycle and cumulative-commitment accounting that the current state machine does not model.
- Differences from x402 matter: no facilitator, a different submitter model (server in pull mode, client in push), different headers and credential formats, an additional payment shape.

## Security considerations

Challenge expiry and binding must be checked by the client; push-mode proofs must be verified (control of the `from` account); a server that broadcasts pull-mode transactions is trusted to broadcast exactly what was signed (the signed auth entries bind the transfer, but OrbitPay still verifies settlement by hash); channel funds are locked in a contract that needs its own review before use (T-06, T-07, T-11-style failure handling for channels).

## Testability

Medium. A local server using the SDK can act as a counterpart in tests; Go-side parsing and validation can be fixture-tested from the draft's examples. Session flows need testnet and channel contract support.

## Implementation feasibility

**Medium.** Charge pull mode is similar in effort to x402 once the specification is stable enough; license and language constraints add work; session mode is a larger separate effort.

## MVP relevance

**Post-MVP unless Gate M passes early.** In the backlog: the gate research issue and a decision issue (EPIC-05). Implementation issues are created only if the gate passes.

## Sources

The four official links above, fetched on 2026-12-15; license and language read through the GitHub API.
