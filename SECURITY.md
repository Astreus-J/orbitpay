# Security Policy

## Status

OrbitPay is **pre-alpha** and is **not approved for production or for real funds**. It currently runs on testnet only, and the API process refuses to start on any other Stellar network. There are no supported production versions yet.

## Security principles

- **Non-custodial.** OrbitPay does not hold user funds or user private keys. Signing stays with the user or an explicitly authorized wallet.
- **Deterministic authorization.** Payment authorization is made by explicit, auditable, reproducible rules. It is never delegated to an AI model.
- **Verified settlement.** A payment is settled only when independent evidence says so.
- **Least privilege and defense in depth.** Details in [docs/security/security-architecture.md](docs/security/security-architecture.md); known threats and their mitigations in [docs/security/threat-model.md](docs/security/threat-model.md).
- **The Policy Engine does not replace wallet security.** It decides whether OrbitPay will assist a payment; cryptographic control of funds remains with the wallet.

## Reporting a vulnerability

**Do not open a public issue, pull request or discussion for a vulnerability.**

Use GitHub's private vulnerability reporting:

> <https://github.com/Astreus-J/orbitpay/security/advisories/new>

Include, as far as you can:

- What is affected (component, version or commit) and the impact: for example unauthorized payment execution, policy bypass, wrong settlement state, key or secret exposure.
- Steps to reproduce, on testnet or with mocks.
- Any suggested fix.

**Never include real private keys, seed phrases or production credentials in a report.** If a report requires demonstrating key exposure, describe where it happens and redact the value.

What to expect: maintainers will acknowledge and triage reports as soon as they can and keep you informed. Specific response-time targets will be published when the project has a maintainer rota; none is promised yet.

## Responsible disclosure

- Give us reasonable time to fix before disclosing publicly. We will coordinate a disclosure date with you and credit you if you want.
- Good-faith research is welcome. Test only against your own local instance, testnet, or mocks. Do not attack infrastructure you do not own, including third-party facilitators, relayers and attestation services that OrbitPay integrates with. Report problems in those to their operators.
- Do not access, modify or destroy data that is not yours, and do not degrade service for others.
- There is no bug bounty at this time.

## Scope

In scope: code in this repository, its container image, its CI configuration, and its documentation where it could mislead users into an unsafe configuration.

Out of scope: vulnerabilities in third-party protocols and services (Stellar, x402 facilitators, MPP, Circle CCTP, LayerZero). Report them to their maintainers; tell us too if OrbitPay's use of them makes the impact worse.

## Security-sensitive changes

Pull requests touching authorization, payment state transitions, key or secret handling, protocol adapters, or CI require an explicit security review and a negative test. Issues carry the `security-sensitive` label. Process: [docs/development/workflow.md](docs/development/workflow.md).
