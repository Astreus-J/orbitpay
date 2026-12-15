# Backlog snapshot

> **GitHub is the source of truth.** This file is a generated snapshot for reading and review offline. If it disagrees with the issues, the issues win. Regenerate it; do not edit it by hand.

## Counts

| Classification | Issues | Complexity points |
|---|---:|---:|
| MVP | 105 | 324 |
| Post-MVP | 16 | 41 |
| Future | 4 | 12 |
| **Total** | **125** + 15 epics | **377** |

Complexity points are relative effort (1, 2, 3, 5, 8), not time. No dates are promised.

## Epics

| Epic | Title | Milestone | Scope | Issues | Points | Link |
|---|---|---|---|---:|---:|---|
| EPIC-01 | Project Foundation & Architecture | M1 — Foundation | MVP | 9 | 17 | [#1](https://github.com/Astreus-J/orbitpay/issues/1) |
| EPIC-02 | Orbit Core & Payment Intent Engine | M2 — Core Payment Flow & Stellar | MVP | 12 | 44 | [#2](https://github.com/Astreus-J/orbitpay/issues/2) |
| EPIC-03 | Stellar Integration | M2 — Core Payment Flow & Stellar | MVP | 12 | 44 | [#3](https://github.com/Astreus-J/orbitpay/issues/3) |
| EPIC-04 | x402 Payment Adapter | M3 — Protocol Integration | MVP | 9 | 27 | [#4](https://github.com/Astreus-J/orbitpay/issues/4) |
| EPIC-05 | MPP Payment Adapter | M3 — Protocol Integration | MVP | 2 | 6 | [#5](https://github.com/Astreus-J/orbitpay/issues/5) |
| EPIC-06 | Policy Engine | M4 — Policy Engine | MVP | 15 | 47 | [#6](https://github.com/Astreus-J/orbitpay/issues/6) |
| EPIC-07 | Cross-chain Interoperability | M5 — Interoperability | MVP | 4 | 10 | [#7](https://github.com/Astreus-J/orbitpay/issues/7) |
| EPIC-08 | Circle CCTP Integration | M5 — Interoperability | MVP | 3 | 9 | [#8](https://github.com/Astreus-J/orbitpay/issues/8) |
| EPIC-09 | LayerZero Integration | M5 — Interoperability | Post-MVP | 3 | 9 | [#9](https://github.com/Astreus-J/orbitpay/issues/9) |
| EPIC-10 | Settlement & Verification | M6 — Settlement & Verification | MVP | 10 | 35 | [#10](https://github.com/Astreus-J/orbitpay/issues/10) |
| EPIC-11 | TypeScript SDK | M7 — SDK & MCP | MVP | 11 | 33 | [#11](https://github.com/Astreus-J/orbitpay/issues/11) |
| EPIC-12 | MCP Server | M7 — SDK & MCP | MVP | 6 | 16 | [#12](https://github.com/Astreus-J/orbitpay/issues/12) |
| EPIC-13 | Explorer & Monitoring | M6 — Settlement & Verification | Post-MVP | 6 | 22 | [#13](https://github.com/Astreus-J/orbitpay/issues/13) |
| EPIC-14 | Security & Quality Assurance | M8 — Security & Submission | MVP | 13 | 32 | [#14](https://github.com/Astreus-J/orbitpay/issues/14) |
| EPIC-15 | Documentation & Hackathon Submission | M8 — Security & Submission | MVP | 10 | 26 | [#15](https://github.com/Astreus-J/orbitpay/issues/15) |

## Critical path (MVP)

Longest dependency chain among MVP issues by complexity (48 points). It is where a slip delays everything.

1. **E02-01** Shared kernel: Money, Asset, Network, IDs, Clock _(3)_ [#17](https://github.com/Astreus-J/orbitpay/issues/17)
2. **E02-04** PaymentIntent aggregate and creation use case _(5)_ [#28](https://github.com/Astreus-J/orbitpay/issues/28)
3. **E02-05** Idempotency for intent creation _(3)_ [#46](https://github.com/Astreus-J/orbitpay/issues/46)
4. **E02-07** API: create and read payment intents _(5)_ [#66](https://github.com/Astreus-J/orbitpay/issues/66)
5. **E11-01** Generate SDK types from OpenAPI with a drift check _(3)_ [#96](https://github.com/Astreus-J/orbitpay/issues/96)
6. **E11-04** SDK: Signer interface and a testnet-only local signer _(5)_ [#107](https://github.com/Astreus-J/orbitpay/issues/107)
7. **E11-05** SDK: policy-aware payment request (enforcement level A) _(3)_ [#113](https://github.com/Astreus-J/orbitpay/issues/113)
8. **E11-06** SDK: x402 pay() helper on Stellar using the official client scheme _(5)_ [#117](https://github.com/Astreus-J/orbitpay/issues/117)
9. **E15-01** End-to-end test in CI with a mock chain _(5)_ [#126](https://github.com/Astreus-J/orbitpay/issues/126)
10. **E15-03** Demo environment (testnet only) _(5)_ [#130](https://github.com/Astreus-J/orbitpay/issues/130)
11. **E15-04** Demo script and walkthrough _(3)_ [#134](https://github.com/Astreus-J/orbitpay/issues/134)
12. **E15-07** Submission materials: description, architecture figure, video script _(3)_ [#136](https://github.com/Astreus-J/orbitpay/issues/136)

## Feasibility gates

Implementation issues for gated integrations do not exist. Only research and decision issues do:

- **E03-01** Spike (Gate S): testnet payment through stellar/go rpcclient [#19](https://github.com/Astreus-J/orbitpay/issues/19)
- **E04-01** Gate X research: facilitator access and spec review [#21](https://github.com/Astreus-J/orbitpay/issues/21)
- **E04-02** Spike: x402 buyer flow with the official TypeScript client on testnet [#31](https://github.com/Astreus-J/orbitpay/issues/31)
- **E05-01** Gate M research: spec stability, license, Go feasibility and a testnet charge [#32](https://github.com/Astreus-J/orbitpay/issues/32)
- **E05-02** Decide MPP: implement, defer or drop [#57](https://github.com/Astreus-J/orbitpay/issues/57)
- **E08-01** Gate C: verify testnet contracts on-chain and read the Circle Stellar guides [#36](https://github.com/Astreus-J/orbitpay/issues/36)
- **E08-02** Gate C: recorded testnet round trip (burn, attestation, mint) [#60](https://github.com/Astreus-J/orbitpay/issues/60)
- **E08-03** Decide CCTP: implement, defer or drop [#79](https://github.com/Astreus-J/orbitpay/issues/79)
- **E09-01** Gate L: find an existing OFT/OApp pathway, verifiers and executor on testnet [#37](https://github.com/Astreus-J/orbitpay/issues/37)
- **E09-02** Gate L: delivered testnet transfer tracked in LayerZero Scan [#61](https://github.com/Astreus-J/orbitpay/issues/61)
- **E09-03** Decide LayerZero: implement, defer or drop [#80](https://github.com/Astreus-J/orbitpay/issues/80)

## Recommended order

### M1 — Foundation (11 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E01-01 | Confirm license and copyright holder | MVP | P1 | 1 | — | [#16](https://github.com/Astreus-J/orbitpay/issues/16) |
| E01-02 | Publish the foundation and protect main | MVP | P0 | 2 | E01-01 | [#26](https://github.com/Astreus-J/orbitpay/issues/26) |
| E01-03 | Configure the GitHub Project fields, views and built-in automations | MVP | P1 | 2 | E01-02 | [#38](https://github.com/Astreus-J/orbitpay/issues/38) |
| E01-04 | Review the foundation ADRs and settle the Proposed ones that can be settled | MVP | P1 | 2 | E01-02 | [#39](https://github.com/Astreus-J/orbitpay/issues/39) |
| E01-05 | Lint the OpenAPI contract in CI with a pinned tool | MVP | P2 | 2 | E01-02 | [#40](https://github.com/Astreus-J/orbitpay/issues/40) |
| E01-06 | Independent QA audit of the foundation code | MVP | P1 | 3 | E01-02 | [#41](https://github.com/Astreus-J/orbitpay/issues/41) |
| E01-07 | New-contributor onboarding dry run | MVP | P2 | 1 | E01-02 | [#42](https://github.com/Astreus-J/orbitpay/issues/42) |
| E01-08 | Register OrbitPay in the KZ ledger (optional) | Post-MVP | P3 | 1 | E01-02 | [#43](https://github.com/Astreus-J/orbitpay/issues/43) |
| E01-09 | Adopt GitFlow branching, SemVer tags and English commit convention | MVP | P1 | 3 | E01-02 | [#142](https://github.com/Astreus-J/orbitpay/issues/142) |
| E14-01 | Verify secret scanning and push protection are on; add a CI secret scan | MVP | P0 | 1 | E01-02 | [#44](https://github.com/Astreus-J/orbitpay/issues/44) |
| E14-02 | Add govulncheck, npm audit and dependency review to CI | MVP | P1 | 2 | E01-02 | [#45](https://github.com/Astreus-J/orbitpay/issues/45) |

### M2 — Core Payment Flow & Stellar (24 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E02-01 | Shared kernel: Money, Asset, Network, IDs, Clock | MVP | P0 | 3 | — | [#17](https://github.com/Astreus-J/orbitpay/issues/17) |
| E02-02 | Choose migration tooling and wire it into CI | MVP | P0 | 2 | — | [#18](https://github.com/Astreus-J/orbitpay/issues/18) |
| E03-01 | Spike (Gate S): testnet payment through stellar/go rpcclient | MVP | P0 | 3 | — | [#19](https://github.com/Astreus-J/orbitpay/issues/19) |
| E03-02 | ChainClient port and mock chain with fault injection | MVP | P0 | 3 | — | [#20](https://github.com/Astreus-J/orbitpay/issues/20) |
| E02-03 | PostgreSQL schema v1: intents, idempotency keys, audit events | MVP | P0 | 3 | E02-01, E02-02 | [#27](https://github.com/Astreus-J/orbitpay/issues/27) |
| E02-04 | PaymentIntent aggregate and creation use case | MVP | P0 | 5 | E02-01 | [#28](https://github.com/Astreus-J/orbitpay/issues/28) |
| E03-03 | Stellar adapter: prepare and simulate unsigned payments | MVP | P0 | 5 | E03-01, E03-02 | [#29](https://github.com/Astreus-J/orbitpay/issues/29) |
| E03-04 | Signer port and a testnet-only test signer | MVP | P0 | 3 | E03-02 | [#30](https://github.com/Astreus-J/orbitpay/issues/30) |
| E02-05 | Idempotency for intent creation | MVP | P0 | 3 | E02-03, E02-04 | [#46](https://github.com/Astreus-J/orbitpay/issues/46) |
| E02-06 | Intent store with state compare-and-set using the lifecycle table | MVP | P0 | 5 | E02-03 | [#47](https://github.com/Astreus-J/orbitpay/issues/47) |
| E02-08 | API authentication: scoped agent credentials, stored hashed | MVP | P0 | 5 | E02-03 | [#48](https://github.com/Astreus-J/orbitpay/issues/48) |
| E02-11 | Map domain errors to problem types in one place | MVP | P1 | 2 | E02-04 | [#49](https://github.com/Astreus-J/orbitpay/issues/49) |
| E03-05 | Stellar adapter: submit with ambiguity handling | MVP | P0 | 5 | E03-03 | [#50](https://github.com/Astreus-J/orbitpay/issues/50) |
| E03-06 | Stellar adapter: read result by hash and match it to the intent | MVP | P0 | 5 | E03-03 | [#51](https://github.com/Astreus-J/orbitpay/issues/51) |
| E03-07 | Signer support for Soroban authorization entries | MVP | P1 | 3 | E03-04 | [#52](https://github.com/Astreus-J/orbitpay/issues/52) |
| E03-09 | Account, trustline and balance pre-checks | MVP | P2 | 3 | E03-03 | [#53](https://github.com/Astreus-J/orbitpay/issues/53) |
| E14-03 | CI guard against mainnet configuration | MVP | P1 | 1 | E01-02 | [#54](https://github.com/Astreus-J/orbitpay/issues/54) |
| E02-07 | API: create and read payment intents | MVP | P0 | 5 | E02-05, E02-06, E02-08 | [#66](https://github.com/Astreus-J/orbitpay/issues/66) |
| E02-10 | Payment engine orchestration with ports and test doubles | MVP | P0 | 5 | E02-06, E03-02 | [#67](https://github.com/Astreus-J/orbitpay/issues/67) |
| E03-08 | RPC resilience: timeouts, jittered retries, circuit breaker | MVP | P1 | 3 | E03-05 | [#68](https://github.com/Astreus-J/orbitpay/issues/68) |
| E03-10 | Opt-in testnet integration suite | MVP | P1 | 3 | E03-06 | [#69](https://github.com/Astreus-J/orbitpay/issues/69) |
| E02-09 | Capability, network and asset discovery endpoints | MVP | P1 | 3 | E02-07 | [#87](https://github.com/Astreus-J/orbitpay/issues/87) |
| E02-12 | Per-intent execution lock and double-execution tests | MVP | P0 | 3 | E02-10 | [#88](https://github.com/Astreus-J/orbitpay/issues/88) |
| E03-12 | End-to-end Stellar testnet payment through the API | MVP | P0 | 5 | E02-10, E03-05, E03-06, E03-04 | [#89](https://github.com/Astreus-J/orbitpay/issues/89) |

### M3 — Protocol Integration (11 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E04-01 | Gate X research: facilitator access and spec review | MVP | P0 | 2 | — | [#21](https://github.com/Astreus-J/orbitpay/issues/21) |
| E04-02 | Spike: x402 buyer flow with the official TypeScript client on testnet | MVP | P0 | 3 | E04-01, E03-01 | [#31](https://github.com/Astreus-J/orbitpay/issues/31) |
| E05-01 | Gate M research: spec stability, license, Go feasibility and a testnet charge | MVP | P2 | 5 | E03-01 | [#32](https://github.com/Astreus-J/orbitpay/issues/32) |
| E04-03 | adapters/x402: parse and normalize Stellar exact requirements | MVP | P0 | 3 | E04-02, E02-04 | [#55](https://github.com/Astreus-J/orbitpay/issues/55) |
| E04-09 | Track the smart-account payer limitation | Post-MVP | P3 | 1 | E04-02 | [#56](https://github.com/Astreus-J/orbitpay/issues/56) |
| E05-02 | Decide MPP: implement, defer or drop | MVP | P2 | 1 | E05-01 | [#57](https://github.com/Astreus-J/orbitpay/issues/57) |
| E04-04 | Hostile-input and fuzz tests for x402 parsing | MVP | P0 | 3 | E04-03 | [#70](https://github.com/Astreus-J/orbitpay/issues/70) |
| E04-05 | API: create an intent from x402 requirements and accept a settlement report | MVP | P0 | 5 | E02-07, E04-03 | [#90](https://github.com/Astreus-J/orbitpay/issues/90) |
| E04-06 | Verify facilitator settlement from the chain | MVP | P0 | 5 | E03-06, E04-05 | [#97](https://github.com/Astreus-J/orbitpay/issues/97) |
| E04-07 | Facilitator URL and API key as configuration secrets | MVP | P1 | 2 | E04-05 | [#98](https://github.com/Astreus-J/orbitpay/issues/98) |
| E14-07 | Replay protection tests | MVP | P0 | 3 | E03-07, E04-06 | [#109](https://github.com/Astreus-J/orbitpay/issues/109) |

### M4 — Policy Engine (15 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E06-01 | Policy domain types: Policy, PolicyVersion, Rule, Decision, Reason | MVP | P0 | 3 | E02-01 | [#33](https://github.com/Astreus-J/orbitpay/issues/33) |
| E06-02 | Evaluator core: deny by default, BLOCK > REVIEW > APPROVE, determinism | MVP | P0 | 5 | E06-01 | [#58](https://github.com/Astreus-J/orbitpay/issues/58) |
| E06-03 | Rule: maximum transaction value | MVP | P0 | 2 | E06-02 | [#71](https://github.com/Astreus-J/orbitpay/issues/71) |
| E06-04 | Rules: allowed networks and allowed assets | MVP | P0 | 2 | E06-02 | [#72](https://github.com/Astreus-J/orbitpay/issues/72) |
| E06-05 | Rule: recipient allowlist | MVP | P0 | 2 | E06-02 | [#73](https://github.com/Astreus-J/orbitpay/issues/73) |
| E06-06 | Rule: daily and periodic spending limits with locked spending state | MVP | P0 | 5 | E06-02, E02-06 | [#74](https://github.com/Astreus-J/orbitpay/issues/74) |
| E06-07 | Agent-specific permissions and policy assignment | MVP | P1 | 3 | E06-02, E02-08 | [#75](https://github.com/Astreus-J/orbitpay/issues/75) |
| E06-08 | Human approval for REVIEW decisions | MVP | P1 | 5 | E06-02, E02-08 | [#76](https://github.com/Astreus-J/orbitpay/issues/76) |
| E06-09 | Decision explanations, audit records and replay | MVP | P0 | 3 | E06-02 | [#77](https://github.com/Astreus-J/orbitpay/issues/77) |
| E06-10 | Policy storage, versioning and API | MVP | P0 | 5 | E06-01, E02-03, E02-08 | [#78](https://github.com/Astreus-J/orbitpay/issues/78) |
| E06-11 | Dry-run endpoint: POST /v1/policy-evaluations | MVP | P2 | 2 | E06-10 | [#91](https://github.com/Astreus-J/orbitpay/issues/91) |
| E06-12 | Concurrency and bypass test campaign for the Policy Engine | MVP | P0 | 3 | E06-06, E06-08 | [#92](https://github.com/Astreus-J/orbitpay/issues/92) |
| E06-13 | Integrate policy into the payment flow: authorize before any signature request | MVP | P0 | 3 | E02-10, E06-02, E06-09 | [#93](https://github.com/Astreus-J/orbitpay/issues/93) |
| E06-14 | State the enforcement level in README, SECURITY and SDK docs | MVP | P1 | 1 | E06-13 | [#99](https://github.com/Astreus-J/orbitpay/issues/99) |
| E06-15 | Spike: signer-gated enforcement (level B) | Post-MVP | P2 | 3 | E06-13 | [#100](https://github.com/Astreus-J/orbitpay/issues/100) |

### M5 — Interoperability (10 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E07-01 | Design the BridgeAdapter port and route/leg model | MVP | P2 | 3 | — | [#22](https://github.com/Astreus-J/orbitpay/issues/22) |
| E07-02 | Recovery model for stuck cross-chain payments | Post-MVP | P2 | 3 | E07-01 | [#34](https://github.com/Astreus-J/orbitpay/issues/34) |
| E07-04 | Draft the route quote API in OpenAPI (not implemented) | Future | P3 | 2 | E07-01 | [#35](https://github.com/Astreus-J/orbitpay/issues/35) |
| E08-01 | Gate C: verify testnet contracts on-chain and read the Circle Stellar guides | MVP | P2 | 3 | E03-01 | [#36](https://github.com/Astreus-J/orbitpay/issues/36) |
| E09-01 | Gate L: find an existing OFT/OApp pathway, verifiers and executor on testnet | Post-MVP | P2 | 3 | E03-01 | [#37](https://github.com/Astreus-J/orbitpay/issues/37) |
| E07-03 | Cross-chain timeout and failure test plan | Post-MVP | P2 | 2 | E07-02 | [#59](https://github.com/Astreus-J/orbitpay/issues/59) |
| E08-02 | Gate C: recorded testnet round trip (burn, attestation, mint) | MVP | P2 | 5 | E08-01, E03-04 | [#60](https://github.com/Astreus-J/orbitpay/issues/60) |
| E09-02 | Gate L: delivered testnet transfer tracked in LayerZero Scan | Post-MVP | P3 | 5 | E09-01, E03-04 | [#61](https://github.com/Astreus-J/orbitpay/issues/61) |
| E08-03 | Decide CCTP: implement, defer or drop | MVP | P2 | 1 | E08-02 | [#79](https://github.com/Astreus-J/orbitpay/issues/79) |
| E09-03 | Decide LayerZero: implement, defer or drop | Post-MVP | P3 | 1 | E09-02 | [#80](https://github.com/Astreus-J/orbitpay/issues/80) |

### M6 — Settlement & Verification (18 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E13-01 | Decide whether an explorer is justified for the MVP | MVP | P2 | 1 | — | [#23](https://github.com/Astreus-J/orbitpay/issues/23) |
| E10-01 | Settlement module: evidence model and store | MVP | P0 | 3 | E02-03 | [#62](https://github.com/Astreus-J/orbitpay/issues/62) |
| E10-05 | Append-only audit log with hash chain and verification job | MVP | P1 | 5 | E02-03 | [#63](https://github.com/Astreus-J/orbitpay/issues/63) |
| E13-02 | Readiness endpoint probing dependencies | MVP | P1 | 2 | E02-03 | [#64](https://github.com/Astreus-J/orbitpay/issues/64) |
| E03-11 | Verification reads through a second RPC | Post-MVP | P2 | 3 | E03-06 | [#81](https://github.com/Astreus-J/orbitpay/issues/81) |
| E10-02 | Verifier for single-chain Stellar payments | MVP | P0 | 5 | E10-01, E03-06 | [#82](https://github.com/Astreus-J/orbitpay/issues/82) |
| E13-03 | Prometheus metrics | Post-MVP | P2 | 3 | E13-02 | [#83](https://github.com/Astreus-J/orbitpay/issues/83) |
| E10-03 | Drive lifecycle transitions from evidence | MVP | P0 | 5 | E10-02, E02-06 | [#94](https://github.com/Astreus-J/orbitpay/issues/94) |
| E13-04 | OpenTelemetry tracing | Future | P3 | 3 | E13-03 | [#95](https://github.com/Astreus-J/orbitpay/issues/95) |
| E10-04 | Receipts: canonical content and digest | MVP | P0 | 3 | E10-03 | [#101](https://github.com/Astreus-J/orbitpay/issues/101) |
| E10-07 | Failure classification: stage and funds-at-risk | MVP | P1 | 3 | E10-03 | [#102](https://github.com/Astreus-J/orbitpay/issues/102) |
| E10-08 | Expiry and timeouts for non-terminal states | MVP | P1 | 3 | E10-03 | [#103](https://github.com/Astreus-J/orbitpay/issues/103) |
| E10-10 | Audit-trail and state-machine tamper test campaign | MVP | P1 | 3 | E10-05, E10-03 | [#104](https://github.com/Astreus-J/orbitpay/issues/104) |
| E14-09 | Coverage thresholds for money, policy and state packages | MVP | P2 | 2 | E06-02, E10-03 | [#105](https://github.com/Astreus-J/orbitpay/issues/105) |
| E10-06 | API: GET /v1/payment-intents/{id}/receipt | MVP | P1 | 2 | E10-04 | [#110](https://github.com/Astreus-J/orbitpay/issues/110) |
| E10-09 | Spike: receipt signing key and format | Post-MVP | P2 | 3 | E10-04 | [#111](https://github.com/Astreus-J/orbitpay/issues/111) |
| E13-05 | apps/explorer: read-only payments and receipts UI | Post-MVP | P3 | 8 | E13-01, E10-06 | [#116](https://github.com/Astreus-J/orbitpay/issues/116) |
| E13-06 | Public receipt verification page | Future | P3 | 5 | E13-05 | [#120](https://github.com/Astreus-J/orbitpay/issues/120) |

### M7 — SDK & MCP (20 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E11-09 | Decide package name and registry; publication policy | Post-MVP | P2 | 1 | — | [#24](https://github.com/Astreus-J/orbitpay/issues/24) |
| E12-01 | Design the MCP tool surface | MVP | P1 | 2 | — | [#25](https://github.com/Astreus-J/orbitpay/issues/25) |
| E14-05 | Rate limits and request size limits | MVP | P1 | 3 | E02-08 | [#84](https://github.com/Astreus-J/orbitpay/issues/84) |
| E14-08 | Credential rotation and revocation | MVP | P1 | 3 | E02-08 | [#85](https://github.com/Astreus-J/orbitpay/issues/85) |
| E11-01 | Generate SDK types from OpenAPI with a drift check | MVP | P1 | 3 | E01-05, E02-07 | [#96](https://github.com/Astreus-J/orbitpay/issues/96) |
| E11-02 | SDK: payment intent client with idempotency keys | MVP | P0 | 3 | E11-01 | [#106](https://github.com/Astreus-J/orbitpay/issues/106) |
| E11-04 | SDK: Signer interface and a testnet-only local signer | MVP | P0 | 5 | E11-01 | [#107](https://github.com/Astreus-J/orbitpay/issues/107) |
| E11-07 | SDK: discovery of capabilities, networks and assets | MVP | P1 | 2 | E02-09, E11-01 | [#108](https://github.com/Astreus-J/orbitpay/issues/108) |
| E11-03 | SDK: typed errors and safe retries | MVP | P1 | 3 | E11-02 | [#112](https://github.com/Astreus-J/orbitpay/issues/112) |
| E11-05 | SDK: policy-aware payment request (enforcement level A) | MVP | P0 | 3 | E11-04, E06-13 | [#113](https://github.com/Astreus-J/orbitpay/issues/113) |
| E12-02 | packages/mcp-server skeleton on top of the SDK | MVP | P1 | 3 | E12-01, E11-02 | [#114](https://github.com/Astreus-J/orbitpay/issues/114) |
| E11-06 | SDK: x402 pay() helper on Stellar using the official client scheme | MVP | P0 | 5 | E11-05, E04-05, E04-02 | [#117](https://github.com/Astreus-J/orbitpay/issues/117) |
| E11-08 | SDK: settlement status and receipt retrieval | MVP | P1 | 2 | E10-06, E11-01 | [#118](https://github.com/Astreus-J/orbitpay/issues/118) |
| E04-08 | Example: an agent paying a local x402 resource on testnet | MVP | P1 | 3 | E04-06, E11-06 | [#121](https://github.com/Astreus-J/orbitpay/issues/121) |
| E11-10 | Developer examples: quickstart and agent payment | MVP | P1 | 3 | E11-06 | [#122](https://github.com/Astreus-J/orbitpay/issues/122) |
| E11-11 | Security review of the SDK signing code | MVP | P0 | 3 | E11-06 | [#123](https://github.com/Astreus-J/orbitpay/issues/123) |
| E12-03 | Tools: capabilities, create intent, status, receipt | MVP | P1 | 3 | E12-02, E11-07, E11-08 | [#124](https://github.com/Astreus-J/orbitpay/issues/124) |
| E12-04 | Tool: pay (policy-aware, level A) | MVP | P1 | 3 | E12-03, E11-05 | [#128](https://github.com/Astreus-J/orbitpay/issues/128) |
| E12-05 | Prompt-injection test campaign for MCP | MVP | P1 | 3 | E12-04 | [#131](https://github.com/Astreus-J/orbitpay/issues/131) |
| E12-06 | MCP documentation and client configuration example | MVP | P2 | 2 | E12-04 | [#132](https://github.com/Astreus-J/orbitpay/issues/132) |

### M8 — Security & Submission (16 issues)

| Issue | Title | Scope | Pri | Pts | Depends on | Link |
|---|---|---|---|---:|---|---|
| E14-10 | Container image scan | Post-MVP | P2 | 2 | E01-02 | [#65](https://github.com/Astreus-J/orbitpay/issues/65) |
| E15-06 | API reference from OpenAPI | MVP | P2 | 2 | E01-05 | [#86](https://github.com/Astreus-J/orbitpay/issues/86) |
| E14-06 | Log-leak tests across modules | MVP | P1 | 2 | E02-08, E04-07 | [#115](https://github.com/Astreus-J/orbitpay/issues/115) |
| E14-04 | Authorization test suite: no IDOR on any resource | MVP | P0 | 3 | E02-07, E10-06, E06-10 | [#119](https://github.com/Astreus-J/orbitpay/issues/119) |
| E14-11 | Threat model walk: each row has a test or an accepted risk | MVP | P0 | 3 | E14-04, E14-06, E14-07, E06-12, E10-10 | [#125](https://github.com/Astreus-J/orbitpay/issues/125) |
| E15-01 | End-to-end test in CI with a mock chain | MVP | P0 | 5 | E10-03, E06-13, E11-06 | [#126](https://github.com/Astreus-J/orbitpay/issues/126) |
| E15-02 | Recorded testnet evidence of an x402 payment, verified from the chain | MVP | P0 | 3 | E11-06, E10-03 | [#127](https://github.com/Astreus-J/orbitpay/issues/127) |
| E14-12 | MVP security review with parecer | MVP | P0 | 5 | E14-11, E15-01 | [#129](https://github.com/Astreus-J/orbitpay/issues/129) |
| E15-03 | Demo environment (testnet only) | MVP | P0 | 5 | E15-01 | [#130](https://github.com/Astreus-J/orbitpay/issues/130) |
| E14-13 | Plan the external audit and mainnet readiness criteria | Future | P3 | 2 | E14-12 | [#133](https://github.com/Astreus-J/orbitpay/issues/133) |
| E15-04 | Demo script and walkthrough | MVP | P0 | 3 | E15-03 | [#134](https://github.com/Astreus-J/orbitpay/issues/134) |
| E15-05 | README and docs final truth pass | MVP | P0 | 2 | E15-03 | [#135](https://github.com/Astreus-J/orbitpay/issues/135) |
| E15-07 | Submission materials: description, architecture figure, video script | MVP | P0 | 3 | E15-04 | [#136](https://github.com/Astreus-J/orbitpay/issues/136) |
| E15-08 | Known limitations section | MVP | P0 | 1 | E15-05 | [#137](https://github.com/Astreus-J/orbitpay/issues/137) |
| E15-09 | Release and versioning decision | Post-MVP | P2 | 1 | E15-05 | [#138](https://github.com/Astreus-J/orbitpay/issues/138) |
| E15-10 | Publish the post-hackathon roadmap | Post-MVP | P3 | 1 | E15-07 | [#139](https://github.com/Astreus-J/orbitpay/issues/139) |
