# Data flow

Status: **Proposed**. Flows describe the intended behavior of features that are not implemented yet. Where a step depends on an unvalidated integration it says so.

Legend: `→` call, `⇢` asynchronous observation. "Signer" is whatever holds the user's key, outside OrbitPay.

## Flow 1 — Direct Stellar payment (MVP core)

```text
agent          API/payment-engine     policy-engine    Signer          adapters/stellar     settlement
  │ POST /v1/payment-intents (Idempotency-Key)
  ├──────────────▶│ create intent: REQUESTED
  │               ├─evaluate(policy, intent)──▶│
  │               │◀───── APPROVE | REVIEW | BLOCK + reasons ┤
  │               │ APPROVE → AUTHORIZED   (REVIEW waits for approval; BLOCK → FAILED)
  │               ├─build unsigned tx / simulate ─────────────────────────▶│
  │               ├─request signature (payload + decision) ─▶│
  │               │◀──────────────────── signed tx ──────────┤
  │               ├─submit ───────────────────────────────────────────────▶│  → SUBMITTED
  │               │                                         ⇢ read result by hash
  │               │                                                        ├─evidence─▶│
  │               │◀──────────────── SOURCE_CHAIN_CONFIRMED (evidence) ────────────────┤
  │               │◀──────────────── VERIFIED + receipt ───────────────────────────────┤
  │ GET /v1/payment-intents/{id}, GET .../receipt
```

Notes: the policy decision is made **before** a signature is requested and travels with the request so a signer can refuse to sign without it (enforcement levels in ADR-0007). The unsigned payload never contains secrets.

## Flow 2 — x402 buyer payment on Stellar (MVP)

x402 (v2, scheme `exact`) on Stellar: the buyer signs Soroban authorization entries for a SEP-41 `transfer`; the **facilitator** rebuilds and submits the transaction and pays the fee. Source: official scheme specification, see [x402 assessment](../integrations/x402.md).

```text
agent ─▶ resource server:  GET /resource
agent ◀─ 402 Payment Required (PaymentRequirements: scheme exact, stellar:testnet, asset, amount, payTo)
agent ─▶ SDK.pay(requirements)
SDK ─▶ OrbitPay API: create intent from requirements       (normalized by adapters/x402)
API ─▶ policy-engine → APPROVE ... → AUTHORIZED
SDK (next to the key): build transfer invocation, simulate, sign auth entries   (@x402/stellar client scheme)
agent ─▶ resource server: GET /resource + payment payload
resource server ─▶ facilitator /verify, then /settle        (facilitator submits to Stellar)
agent ◀─ 200 + settlement response (transaction hash)
SDK ─▶ OrbitPay API: report settlement response
API/settlement: read the transaction by hash from Stellar RPC, match to the intent, → SOURCE_CHAIN_CONFIRMED → VERIFIED
```

The settlement response from a facilitator is a **claim**. OrbitPay verifies it against the chain before `VERIFIED`.

## Flow 3 — MPP charge on Stellar (gated, post-MVP candidate)

MPP's Stellar charge intent has pull mode (the client signs auth entries; the server broadcasts) and push mode (the client broadcasts and presents a hash plus proof of control). No facilitator is involved. Same shape as Flow 2 with a different challenge/credential exchange (HTTP `WWW-Authenticate` / `Authorization` with the `Payment` scheme). Do not assume it behaves like x402: [MPP assessment](../integrations/mpp.md).

## Flow 4 — Cross-chain with CCTP (gated, post-MVP candidate)

```text
intent (Stellar USDC → EVM USDC) → policy → AUTHORIZED
SDK/Signer: approve allowance, then deposit_for_burn on Stellar      (two invocations)  → SUBMITTED
Stellar: burn confirmed                                              → SOURCE_CHAIN_CONFIRMED
Circle attestation API: message + attestation available (finalized threshold)  → MESSAGE_DELIVERED
destination: receiveMessage (self-mint or forwarding service)        → DESTINATION_CHAIN_SETTLED
settlement: re-read burn and mint, check amount (6 vs 7 decimals)    → VERIFIED
```

Precision: Stellar USDC has 7 decimals, CCTP messages 6; the seventh decimal is not burned, and OrbitPay must show the user exactly what moves.

## Flow 5 — Cross-chain with LayerZero (gated, future)

Only meaningful when an OFT exists for the asset on both ends with a configured pathway. Otherwise there is nothing to send. See [LayerZero assessment](../integrations/layerzero.md). Delivery and execution can coincide in one destination transaction.

## Data at rest

| Data | Store | Sensitivity |
|---|---|---|
| Intents, decisions, approvals, evidence, receipts, audit events | PostgreSQL | Business-sensitive; addresses and amounts, no keys |
| API credentials | PostgreSQL, **hashed** | Secret; never logged |
| Rate-limit counters, short-lived caches, job queues | Redis | Non-authoritative; loss must not lose or duplicate a payment |
| Logs | stdout (JSON) | Redacted: no query strings, no auth headers, no payloads with credentials |
