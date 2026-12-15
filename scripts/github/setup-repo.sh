#!/usr/bin/env bash
# Idempotent GitHub configuration for the OrbitPay repository:
# labels, milestones, repository settings and security features.
#
# GitFlow (ADR-0015): squash merge for feature/bugfix into develop, merge commits for release,
# hotfix and the main -> develop back-merge. The default branch must be `develop` (set separately:
# gh api -X PATCH repos/OWNER/REPO -f default_branch=develop).
#
# Needs: gh authenticated with the `repo` scope, admin permission on the repository.
# Safe to re-run. Does not touch branch rulesets (see apply-ruleset.sh) or Projects
# (see setup-project.sh).
#
#   scripts/github/setup-repo.sh [owner/repo]
set -euo pipefail

REPO="${1:-Astreus-J/orbitpay}"
echo "Configuring ${REPO}"

# ---------------------------------------------------------------- labels
# name|color|description   (see docs/decisions/0013-repository-and-workflow-conventions.md)
LABELS='
type:epic|5319e7|Large body of work made of child issues
type:feature|a2eeef|New capability
type:task|c5def5|Small, independently verifiable implementation work
type:bug|d73a4a|Behavior differs from the documented behavior
type:research|fbca04|Investigation or feasibility gate; produces a document, not product code
type:documentation|0075ca|Documentation only
type:security|b60205|Security hardening or review work
priority:P0|b60205|Critical: blocks the MVP or is a security risk
priority:P1|d93f0b|High
priority:P2|fbca04|Medium
priority:P3|0e8a16|Low
module:core|1d76db|Core payment engine, API, shared kernel
module:stellar|1d76db|Stellar integration
module:x402|1d76db|x402 protocol adapter
module:mpp|1d76db|Machine Payments Protocol adapter
module:policy|1d76db|Policy Engine
module:interoperability|1d76db|Cross-chain interoperability layer
module:cctp|1d76db|Circle CCTP integration
module:layerzero|1d76db|LayerZero integration
module:settlement|1d76db|Settlement and verification
module:sdk|1d76db|TypeScript SDK
module:mcp|1d76db|MCP server
module:explorer|1d76db|Explorer and monitoring
module:infrastructure|1d76db|CI, Docker, tooling, repository
status:blocked|e99695|Blocked: the issue says by what (issue, gate or decision)
role:kz-pm|bfd4f2|KZ role accountable: planning, prioritization, tracking
role:kz-dev|bfd4f2|KZ role accountable: implementation and architecture
role:kz-qa|bfd4f2|KZ role accountable: audit, tests and security review
scope:mvp|0e8a16|Essential for the hackathon MVP
scope:post-mvp|fbca04|Valuable, not required for the hackathon
scope:future|cfd3d7|Long-term product capability
feasibility-gate|d4c5f9|A feasibility gate that must pass before dependent work starts
good first issue|7057ff|Good for newcomers
help wanted|008672|Extra attention is welcome
hackathon|ff7619|Needed for the hackathon submission
security-sensitive|b60205|Touches authorization, state, keys, adapters or CI: needs security review
'

while IFS='|' read -r name color desc; do
  [ -z "${name}" ] && continue
  gh label create "${name}" --repo "${REPO}" --color "${color}" --description "${desc}" --force >/dev/null
  echo "label: ${name}"
done <<< "${LABELS}"

# GitHub's default labels that duplicate the type:* taxonomy. Removed only if present.
for dup in bug documentation enhancement; do
  if gh label delete "${dup}" --repo "${REPO}" --yes >/dev/null 2>&1; then echo "removed default label: ${dup}"; fi
done

# ------------------------------------------------------------ milestones
# title|description. No due dates: none were given and none are invented.
MILESTONES='
M1 — Foundation|Objective: repository, architecture, ADRs, CI, dev environment and backlog exist. Exit: a new contributor can run the tests from the README.
M2 — Core Payment Flow & Stellar|Objective: payment intents and Stellar testnet execution. Exit: an intent is created idempotently and a testnet payment is executed with an external signer and its confirmation tracked.
M3 — Protocol Integration|Objective: x402 on Stellar; MPP gate. Exit: an agent completes an x402 payment on testnet through OrbitPay; the MPP gate is decided and implemented only if it passed.
M4 — Policy Engine|Objective: deterministic authorization. Exit: payments are authorized by rules with APPROVE/REVIEW/BLOCK, explanations and audit history; negative tests prove limits hold.
M5 — Interoperability|Objective: cross-chain architecture and gates. Exit: CCTP and LayerZero gates are decided with recorded evidence; only passed integrations are implemented.
M6 — Settlement & Verification|Objective: evidence-backed settlement. Exit: state machine in use, independent confirmation verification, receipts; explorer only if justified.
M7 — SDK & MCP|Objective: developer experience. Exit: a developer runs an agent payment through the SDK and through MCP from documented examples.
M8 — Security & Submission|Objective: security review, end-to-end tests, demo and submission. Exit: e2e green, MVP security review done, demo environment and submission materials ready.
'

existing="$(gh api "repos/${REPO}/milestones?state=all&per_page=100" --jq '.[].title')"
while IFS='|' read -r title desc; do
  [ -z "${title}" ] && continue
  if grep -qxF "${title}" <<< "${existing}"; then
    echo "milestone exists: ${title}"
  else
    gh api --method POST "repos/${REPO}/milestones" -f title="${title}" -f description="${desc}" -f state=open >/dev/null
    echo "milestone created: ${title}"
  fi
done <<< "${MILESTONES}"

# -------------------------------------------------------------- settings
gh api --method PATCH "repos/${REPO}" \
  -f description="Open-source financial infrastructure for autonomous agents." \
  -F has_wiki=false \
  -F has_projects=true \
  -F allow_squash_merge=true \
  -F allow_merge_commit=true \
  -F allow_rebase_merge=false \
  -F allow_auto_merge=false \
  -F delete_branch_on_merge=true \
  -f squash_merge_commit_title=PR_TITLE \
  -f squash_merge_commit_message=PR_BODY \
  -f merge_commit_title=PR_TITLE \
  -f merge_commit_message=PR_BODY >/dev/null
echo "repository settings applied"

gh api --method PUT "repos/${REPO}/topics" \
  -f "names[]=stellar" -f "names[]=soroban" -f "names[]=ai-agents" -f "names[]=payments" \
  -f "names[]=x402" -f "names[]=mcp" -f "names[]=golang" -f "names[]=typescript" >/dev/null
echo "topics set"

# ---------------------------------------------------- security features
# Each call is independent: report failures without stopping, since availability depends on plan/visibility.
try() { local what="$1"; shift; if "$@" >/dev/null 2>&1; then echo "enabled: ${what}"; else echo "NOT enabled (needs manual action or plan support): ${what}"; fi; }

try "private vulnerability reporting" gh api --method PUT "repos/${REPO}/private-vulnerability-reporting"
try "Dependabot alerts"               gh api --method PUT "repos/${REPO}/vulnerability-alerts"
try "Dependabot security updates"     gh api --method PUT "repos/${REPO}/automated-security-fixes"
try "secret scanning + push protection" gh api --method PATCH "repos/${REPO}" \
  -f "security_and_analysis[secret_scanning][status]=enabled" \
  -f "security_and_analysis[secret_scanning_push_protection][status]=enabled"

echo "done"
