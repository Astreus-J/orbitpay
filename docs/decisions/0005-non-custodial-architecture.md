# ADR-0005: Non-custodial architecture

- **Date:** 2026-12-15
- **Origin:** project brief ("OrbitPay must not become a custodian of user funds")

## Status

Accepted. The design of specific signer integrations is open and tracked in EPIC-03 and EPIC-06.

## Context

Holding user keys would make OrbitPay a custodian: a prime target, a legal and operational burden, and a contradiction of the product's trust model. At the same time the product must let agents pay without a human signing each transaction.

## Decision

1. OrbitPay's backend never holds, receives, logs or stores user private keys, seeds or equivalent signing material. No schema may contain a field intended for them.
2. Signing is performed through a **`Signer` port implemented outside OrbitPay's trust boundary**: the key in the agent's own process (through the SDK), a wallet, or an explicitly authorized wallet service chosen by the user.
3. The `Signer` interface supports signing whole transactions **and** Soroban authorization entries (required by x402 and MPP pull mode).
4. A fee-sponsoring or submitting third party (an x402 facilitator, an MPP server) never receives payer keys; it receives signed payloads.
5. The Policy Engine is not a substitute for key security ([ADR-0007](0007-policy-engine-design.md)).
6. Test keys exist only on testnet, are generated at run time, and are never committed.

## Alternatives considered

- **Custodial wallets.** Simplest agent UX, but contradicts the brief, the risk model and open-source trust. Rejected.
- **Backend-held delegated keys with spending caps.** Still custody of a key that can move funds. Rejected.
- **MPC / threshold signing service.** Interesting for later; a separate, audited component with its own ADR if ever pursued.
- **Smart-account session keys enforced on-chain.** The strongest non-custodial control for agents; a Future path that needs a contract ([Soroban assessment](../integrations/soroban.md)).

## Consequences

- OrbitPay cannot pay on a user's behalf unless a signer cooperates; flows are designed around that (SDK-side signing in the MVP).
- The backend breach blast radius excludes user funds.
- A legal classification of this design is not asserted; qualified review is needed before production use.
- Server-initiated payments (for example scheduled) require a signer that supports unattended signing under limits; that is a design topic for the policy enforcement levels.
