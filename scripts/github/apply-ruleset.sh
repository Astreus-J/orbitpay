#!/usr/bin/env bash
# Creates or updates the "main protection" ruleset from ruleset-main.json.
#
# Run it AFTER the first push, once `main` exists and the CI workflows have run at least once
# (required checks are matched by name). The ruleset has no bypass actors: from then on, changes
# to main go through pull requests, including the maintainer's own.
#
#   scripts/github/apply-ruleset.sh [owner/repo]
set -euo pipefail

REPO="${1:-Astreus-J/orbitpay}"
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

id="$(gh api "repos/${REPO}/rulesets" --jq '.[] | select(.name=="main protection") | .id' || true)"
if [ -n "${id}" ]; then
  gh api --method PUT "repos/${REPO}/rulesets/${id}" --input "${DIR}/ruleset-main.json" >/dev/null
  echo "ruleset updated (id ${id})"
else
  gh api --method POST "repos/${REPO}/rulesets" --input "${DIR}/ruleset-main.json" >/dev/null
  echo "ruleset created"
fi
