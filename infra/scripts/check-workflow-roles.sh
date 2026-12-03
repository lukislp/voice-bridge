#!/usr/bin/env bash
# Fails when the Deploy infra workflow does not keep the two roles apart:
#  - the plan job assumes the read-only plan role (AWS_PLAN_ROLE_ARN), never the deploy role, never runs apply,
#    and plans with -lock=false (the plan role may not write the lock object);
#  - the apply job assumes the deploy role (AWS_DEPLOY_ROLE_ARN), never the plan role;
#  - both jobs mask the account id (::add-mask::) before anything else can print it.
# Comment lines are ignored, so a comment may name any of these.
# Usage: infra/scripts/check-workflow-roles.sh [workflow-file]
set -euo pipefail

file="${1:-$(cd "$(dirname "$0")/../.." && pwd)/.github/workflows/deploy-infra.yml}"
status=0

# The body of one job (a two-space-indented key under jobs:), without comment lines.
job_body() {
  awk -v job="$1" '
    /^jobs:/ { seen = 1; next }
    seen && /^[^ #]/ { injob = 0 }
    seen && /^  [A-Za-z0-9_-]+:[[:space:]]*$/ { injob = ($1 == job ":"); next }
    seen && injob { print }
  ' "$file" | grep -vE '^[[:space:]]*#' || true
}

plan="$(job_body plan)"
apply="$(job_body apply)"

fail() {
  echo "::error file=$file::$1"
  status=1
}

[ -n "$plan" ] || fail "no plan job found"
[ -n "$apply" ] || fail "no apply job found"

grep -q 'vars\.AWS_PLAN_ROLE_ARN' <<< "$plan" || fail "the plan job must assume the role in vars.AWS_PLAN_ROLE_ARN"
if grep -q 'AWS_DEPLOY_ROLE_ARN' <<< "$plan"; then
  fail "the plan job must not name the deploy role"
fi
if grep -qE 'tofu[^|]* apply' <<< "$plan"; then
  fail "the plan job must not apply"
fi
grep -qE 'tofu[^|]* plan .*-lock=false' <<< "$plan" || fail "the plan job must plan with -lock=false: the plan role may not write the lock object"

grep -q 'vars\.AWS_DEPLOY_ROLE_ARN' <<< "$apply" || fail "the apply job must assume the role in vars.AWS_DEPLOY_ROLE_ARN"
if grep -q 'AWS_PLAN_ROLE_ARN' <<< "$apply"; then
  fail "the apply job must not name the plan role"
fi

for job in plan apply; do
  body="$plan"
  [ "$job" = apply ] && body="$apply"
  grep -q '::add-mask::' <<< "$body" || fail "the $job job must mask the account id with ::add-mask::"
done

if [ "$status" -eq 0 ]; then
  echo "the plan job uses the read-only plan role, the apply job the deploy role, and both mask the account id"
fi
exit "$status"
