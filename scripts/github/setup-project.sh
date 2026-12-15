#!/usr/bin/env bash
# Creates the "OrbitPay Development" GitHub Project (v2), its fields, links it to the repository
# and adds every issue with field values derived from labels, milestone and the issue header.
#
# STATUS: written but NOT EXECUTED by its author: the token available when it was written lacked the
# `project` scope. Read it, run the first step, and fix anything GitHub changed.
#
# Prerequisite (interactive, done by the repository owner):
#   gh auth refresh -s project
#
#   scripts/github/setup-project.sh [owner] [owner/repo]
#
# Saved views cannot be created with gh or documented GraphQL mutations: configure them in the
# browser using docs/development/github-setup.md.
set -euo pipefail

OWNER="${1:-Astreus-J}"
REPO="${2:-${OWNER}/orbitpay}"
TITLE="OrbitPay Development"

gh auth status 2>&1 | grep -q "project" || {
  echo "The gh token has no 'project' scope. Run: gh auth refresh -s project" >&2
  exit 1
}

# ------------------------------------------------------------- project
num="$(gh project list --owner "${OWNER}" --format json --jq ".projects[] | select(.title==\"${TITLE}\") | .number" | head -n1)"
if [ -z "${num}" ]; then
  num="$(gh project create --owner "${OWNER}" --title "${TITLE}" --format json --jq .number)"
  echo "created project #${num}"
else
  echo "project #${num} exists"
fi
gh project link "${num}" --owner "${OWNER}" --repo "${REPO}" >/dev/null 2>&1 || true

# ---------------------------------------------------------- fields
# Built-in fields reused as they are (do not duplicate): Title, Assignees, Labels, Milestone, Repository.
have="$(gh project field-list "${num}" --owner "${OWNER}" --format json --jq '.fields[].name')"
mkfield() { # name, comma-separated options
  if grep -qxF "$1" <<< "${have}"; then echo "field exists: $1"; return; fi
  gh project field-create "${num}" --owner "${OWNER}" --name "$1" --data-type SINGLE_SELECT --single-select-options "$2" >/dev/null
  echo "field created: $1"
}
mkfield "Priority"     "P0 — Critical,P1 — High,P2 — Medium,P3 — Low"
mkfield "Module"       "core,stellar,x402,mpp,policy,interoperability,cctp,layerzero,settlement,sdk,mcp,explorer,infrastructure"
mkfield "Issue Type"   "Epic,Feature,Task,Bug,Research,Documentation,Security"
mkfield "Complexity"   "1,2,3,5,8"
mkfield "Target Phase" "Phase 1 — Foundation,Phase 2 — Core Payment Flow,Phase 3 — Protocol Integration,Phase 4 — Financial Authorization,Phase 5 — Interoperability,Phase 6 — Verification,Phase 7 — Developer Experience,Phase 8 — Submission"

# Status is built in with default options (Todo, In Progress, Done). Replace them with the KZ-mapped set.
project_id="$(gh project view "${num}" --owner "${OWNER}" --format json --jq .id)"
status_id="$(gh project field-list "${num}" --owner "${OWNER}" --format json --jq '.fields[] | select(.name=="Status") | .id')"
gh api graphql -f query='
mutation($field:ID!){
  updateProjectV2Field(input:{fieldId:$field, singleSelectOptions:[
    {name:"Backlog",     color:GRAY,   description:"Planned, not yet approved to start"},
    {name:"Ready",       color:BLUE,   description:"Meets the Definition of Ready"},
    {name:"In Progress", color:YELLOW, description:"Being implemented"},
    {name:"In Review",   color:PURPLE, description:"PR open: code review and QA audit"},
    {name:"Blocked",     color:RED,    description:"Waiting on something named in the issue"},
    {name:"Done",        color:GREEN,  description:"Merged and accepted"},
    {name:"Cancelled",   color:ORANGE, description:"Not doing it (for example a failed gate)"}
  ]}){ projectV2Field{ ... on ProjectV2SingleSelectField{ name } } }
}' -f field="${status_id}" >/dev/null && echo "Status options set" \
  || echo "WARNING: could not set Status options; set them in the UI (see docs/development/github-setup.md)"

# ---------------------------------------------------------- items
fields_json="$(gh project field-list "${num}" --owner "${OWNER}" --format json)"
field_id()  { jq -r --arg n "$1" '.fields[] | select(.name==$n) | .id' <<< "${fields_json}"; }
option_id() { jq -r --arg n "$1" --arg o "$2" '.fields[] | select(.name==$n) | .options[]? | select(.name|startswith($o)) | .id' <<< "${fields_json}" | head -n1; }

setsel() { # item field option-prefix
  local oid; oid="$(option_id "$2" "$3")"
  [ -n "${oid}" ] && gh project item-edit --id "$1" --project-id "${project_id}" --field-id "$(field_id "$2")" --single-select-option-id "${oid}" >/dev/null
}

phase_for() { case "$1" in
  "M1"*) echo "Phase 1";; "M2"*) echo "Phase 2";; "M3"*) echo "Phase 3";; "M4"*) echo "Phase 4";;
  "M5"*) echo "Phase 5";; "M6"*) echo "Phase 6";; "M7"*) echo "Phase 7";; "M8"*) echo "Phase 8";; esac; }

gh issue list --repo "${REPO}" --state all --limit 500 --json number,url,labels,milestone,body | jq -c '.[]' | while read -r issue; do
  url="$(jq -r .url <<< "${issue}")"
  item="$(gh project item-add "${num}" --owner "${OWNER}" --url "${url}" --format json --jq .id)"
  labels="$(jq -r '.labels[].name' <<< "${issue}")"

  p="$(sed -n 's/^priority:\(P[0-3]\)$/\1/p' <<< "${labels}" | head -n1)"; [ -n "${p}" ] && setsel "${item}" Priority "${p}"
  m="$(sed -n 's/^module:\(.*\)$/\1/p' <<< "${labels}" | head -n1)";       [ -n "${m}" ] && setsel "${item}" Module "${m}"
  t="$(sed -n 's/^type:\(.*\)$/\1/p' <<< "${labels}" | head -n1)"
  [ -n "${t}" ] && setsel "${item}" "Issue Type" "$(tr '[:lower:]' '[:upper:]' <<< "${t:0:1}")${t:1}"
  c="$(jq -r .body <<< "${issue}" | sed -n 's/.*\*\*Complexity:\*\* \([0-9]*\).*/\1/p' | head -n1)"; [ -n "${c}" ] && setsel "${item}" Complexity "${c}"
  ms="$(jq -r '.milestone.title // empty' <<< "${issue}")"
  [ -n "${ms}" ] && { ph="$(phase_for "${ms}")"; [ -n "${ph}" ] && setsel "${item}" "Target Phase" "${ph}"; }

  if grep -qx 'status:blocked' <<< "${labels}"; then setsel "${item}" Status Blocked; else setsel "${item}" Status Backlog; fi
  echo "added ${url}"
done
echo "done: project #${num}"
