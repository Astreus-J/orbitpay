#!/usr/bin/env bash
# Creates or updates the branch rulesets of the GitFlow model
# (docs/decisions/0015-gitflow-branching-and-versioning.md):
#   main protection    from ruleset-main.json     (released code; merge commits only)
#   develop protection from ruleset-develop.json  (integration; squash or merge commits)
#
# Run it once `main` and `develop` exist and the CI jobs have run at least once (required
# checks are matched by name). The rulesets have no bypass actors: from then on, changes to
# either branch go through pull requests, including the maintainer's own.
#
#   scripts/github/apply-ruleset.sh [owner/repo]
set -euo pipefail

REPO="${1:-Astreus-J/orbitpay}"
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

apply() {
  local file="$1" name id
  name="$(jq -r .name "${DIR}/${file}")"
  id="$(gh api "repos/${REPO}/rulesets" --jq ".[] | select(.name==\"${name}\") | .id")"
  if [ -n "${id}" ]; then
    gh api --method PUT "repos/${REPO}/rulesets/${id}" --input "${DIR}/${file}" >/dev/null
    echo "ruleset '${name}' updated (id ${id})"
  else
    gh api --method POST "repos/${REPO}/rulesets" --input "${DIR}/${file}" >/dev/null
    echo "ruleset '${name}' created"
  fi
}

apply ruleset-main.json
apply ruleset-develop.json
