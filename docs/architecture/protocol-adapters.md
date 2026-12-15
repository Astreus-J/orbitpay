# Protocol adapter architecture

Status: **Proposed** ([ADR-0008](../decisions/0008-protocol-adapter-design.md)). The interface below is illustrative; the real one is fixed by the first adapter issue.

## Goal

Normalize protocol-specific requests, responses and payment states into OrbitPay's internal model, **without** pretending that protocols are equivalent. Each adapter is independent, replaceable and tested in isolation.

## Responsibilities

An adapter:

1. **Parses a payment demand** from a protocol (an x402 `PaymentRequirements`, an MPP challenge) into a normalized `PaymentRequirement` (payee, asset, amount, network, validity, protocol context). It treats the demand as **untrusted input**.
2. **Builds the protocol credential or payload** from an already-authorized, already-signed instruction.
3. **Parses the protocol's settlement signal** (a facilitator response, a receipt) into a normalized observation that settlement then verifies against the chain.
4. **Declares its capabilities**: protocol id and version, networks, assets, intents or schemes, and what it cannot do.

An adapter does **not**: decide authorization, hold keys, mark a payment settled, or call other adapters.

## Illustrative port

```go
// Illustrative. Final shape belongs to the first adapter issue.
type ProtocolAdapter interface {
    Capabilities() Capabilities
    ParseDemand(ctx context.Context, in DemandInput) (PaymentRequirement, error)
    BuildCredential(ctx context.Context, req PaymentRequirement, signed SignedInstruction) (Credential, error)
    ParseSettlement(ctx context.Context, raw []byte) (SettlementObservation, error)
}
```

`SettlementObservation` is a claim; `settlement` turns it into evidence by reading the chain.

## x402 and MPP are different

Verified against official documentation on 2026-12-15 (see the integration assessments for sources):

| Aspect | x402 on Stellar | MPP on Stellar |
|---|---|---|
| Specification | `exact` scheme spec in the x402 repository, protocol v2 | `draft-stellar-charge-00` on paymentauth.org plus the HTTP Payment authentication scheme drafts |
| Challenge carrier | `402` with a `PaymentRequired` object; payment sent in a `PAYMENT-SIGNATURE` header | `402` with `WWW-Authenticate: Payment`; credential in `Authorization: Payment` |
| Who submits the transaction | **Facilitator** (rebuilds with its own source account, pays the fee) | Pull mode: the **server** broadcasts. Push mode: the **client** broadcasts and sends a hash plus proof |
| Third party in the loop | Yes: a facilitator (a free public one exists, run on OpenZeppelin Relayer; needs an API key) | No facilitator on Stellar |
| Payment shapes | One-shot `exact` | `charge` (one-shot) and `session` (off-chain commitments over a one-way payment channel contract) |
| Asset model | SEP-41 token contracts only; classic assets are out of the spec | Soroban SAC token transfers |
| Maturity signals | Foundation-hosted spec and multi-language SDKs; an open issue reports that Soroban smart accounts cannot pay with the official client | Internet-Draft style specs; official TypeScript SDK `@stellar/mpp` |

Consequences for the design:

- Normalization must carry **who submits** and **who pays the fee** as first-class facts. They change the risk and how settlement is verified.
- The adapter port cannot assume a facilitator. Where one exists it is an adapter detail.
- `session` has no equivalent in x402; it needs its own states (channel open, commitments, close) and is out of the MVP.

## Where buyer-side logic lives

The official Go x402 SDK has mechanisms for `casper`, `evm` and `svm` but **no Stellar mechanism**; the MPP Stellar SDK is TypeScript only and carries no declared license (so it cannot be copied). Buyer-side steps (build the invocation, simulate, sign authorization entries) must also run **next to the key**. Proposed split, to be confirmed by an ADR amendment after the first spike:

- **SDK (TypeScript):** reuses the official x402 Stellar client scheme for signing; the key never leaves the agent's process.
- **Backend adapter (Go):** parses and validates demands, normalizes, applies policy, and verifies settlement from the chain. For MPP, validation follows the specification, not the SDK's source.

## Defending against malicious protocol responses

A resource server, facilitator or challenge issuer is not trusted. Adapters must:

- Bound response size and nesting; decode strictly; reject unknown critical fields.
- Re-derive and compare, never copy: the payee and amount that policy evaluates must be exactly those that get signed, and those that the chain later shows.
- Reject expired or too-long-lived demands and authorization expirations beyond the allowed ledger window.
- Never follow redirects to other hosts for payment endpoints; pin facilitator URLs from configuration, not from a demand.
- Treat a "success" response as a claim until evidence confirms it.

## Conformance tests

Every adapter ships against a shared contract test suite (normalization round trips, hostile inputs, timeouts, idempotent replays) plus its own recorded fixtures. A new adapter is mergeable when the suite passes, which is how third-party adapters become feasible later.
