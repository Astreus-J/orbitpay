# ADR-0012: License: Apache-2.0

- **Date:** 2026-12-15
- **Origin:** brief ("recommend an appropriate open-source license, explain the choice, and only create the final license after documenting the decision")

## Status

Proposed. The `LICENSE` file contains the official Apache-2.0 text so the repository is internally consistent, but **the project owner must confirm this choice, and the copyright holder wording, before the first public push or release.** If the owner picks another license, this ADR is superseded and `LICENSE`, `package.json` and the OpenAPI `license` field change in one pull request.

## Context

OrbitPay is financial infrastructure intended for broad adoption by developers and companies, and it integrates with ecosystems that largely use permissive licenses. Verified through the GitHub API on 2026-12-15:

| Project | Declared license |
|---|---|
| `stellar/go-stellar-sdk` (earlier `stellar/go`), `stellar/js-stellar-sdk`, `stellar/rs-soroban-sdk` | Apache-2.0 |
| `x402-foundation/x402` | Apache-2.0 |
| `circlefin/evm-cctp-contracts` | Apache-2.0 |
| `LayerZero-Labs/LayerZero-v2` | not asserted by GitHub (mixed licensing; read each package before reuse) |
| `stellar/stellar-mpp-sdk` | **none declared** (cannot be copied or vendored) |

## Decision

License OrbitPay under the **Apache License, Version 2.0**.

Reasons: an explicit patent grant (valuable for payments and protocol work), permissive terms that suit adoption and commercial use, compatibility with the surrounding Apache-2.0 ecosystem, and a well-understood contribution model (contributions are licensed under Apache-2.0, as stated in CONTRIBUTING).

## Alternatives considered

- **MIT.** Simpler and equally permissive, but no explicit patent grant.
- **AGPL-3.0.** Forces network-service source sharing; discourages adoption in the target audience and conflicts with the goal of being foundation infrastructure.
- **MPL-2.0.** File-level copyleft, a reasonable middle; more friction than the benefit warrants now.
- **BSL or source-available.** Not open source; contradicts the brief.

## Consequences

- Anyone can use, modify and commercialize OrbitPay, including hosted services, without sharing changes.
- The patent grant protects users, and terminates for patent aggressors.
- Third-party code with no declared license must not be copied (the MPP Stellar SDK today).
- Copyright holder: the standard appendix placeholder remains; naming the holder (person, organization, "contributors") is the owner's call.
