#!/usr/bin/env bash
# Proves that infra/scripts/check-workflow-roles.sh refuses what it claims to refuse. Each case mutates a small,
# valid copy of the workflow shape and expects a failure; the last cases expect the valid copy and the real
# workflow to pass.
# Usage: infra/scripts/check-workflow-roles-selftest.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
check="$here/check-workflow-roles.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

good="$work/good.yml"
cat > "$good" << 'EOF'
name: Deploy infra
# This comment names AWS_DEPLOY_ROLE_ARN and tofu apply and is ignored.
on:
  workflow_dispatch:
jobs:
  plan:
    environment: plan
    steps:
      - name: Mask the account id
        run: echo "::add-mask::$ACCOUNT"
      - uses: aws-actions/configure-aws-credentials@v0
        with:
          role-to-assume: ${{ vars.AWS_PLAN_ROLE_ARN }}
      - name: Plan
        run: tofu -chdir="infra/live/$APP" plan -input=false -lock=false -out=tfplan
  apply:
    needs: plan
    environment: production
    steps:
      - name: Mask the account id
        run: echo "::add-mask::$ACCOUNT"
      - uses: aws-actions/configure-aws-credentials@v0
        with:
          role-to-assume: ${{ vars.AWS_DEPLOY_ROLE_ARN }}
      - name: Apply
        run: tofu -chdir="infra/live/$APP" apply -input=false -lock-timeout=60s tfplan
EOF

# expect_refused NAME SED_EXPRESSION: the mutated copy must fail the check.
expect_refused() {
  local name="$1" expr="$2" mutated
  mutated="$(mktemp -p "$work")"
  sed "$expr" "$good" > "$mutated"
  if cmp -s "$good" "$mutated"; then
    echo "FAIL: the mutation changed nothing: $name"
    failures=$((failures + 1))
  elif bash "$check" "$mutated" > /dev/null 2>&1; then
    echo "FAIL: not refused: $name"
    failures=$((failures + 1))
  else
    echo "ok: refused: $name"
  fi
}

expect_refused "plan job assumes the deploy role" '0,/AWS_PLAN_ROLE_ARN/s//AWS_DEPLOY_ROLE_ARN/'
expect_refused "apply job assumes the plan role" 's/vars\.AWS_DEPLOY_ROLE_ARN/vars.AWS_PLAN_ROLE_ARN/'
expect_refused "plan job without -lock=false" 's/ -lock=false//'
expect_refused "plan job applies" 's/-input=false -lock=false -out=tfplan/-input=false -lock=false -out=tfplan \&\& tofu apply tfplan/'
expect_refused "no plan role at all" 's/AWS_PLAN_ROLE_ARN/SOMETHING_ELSE/'
expect_refused "no deploy role at all" 's/vars\.AWS_DEPLOY_ROLE_ARN/vars.SOMETHING_ELSE/'
expect_refused "account id not masked" 's/::add-mask::/::notice::/'

if bash "$check" "$good" > /dev/null 2>&1; then
  echo "ok: a valid workflow passes"
else
  echo "FAIL: a valid workflow was refused"
  failures=$((failures + 1))
fi
if bash "$check" > /dev/null 2>&1; then
  echo "ok: the real workflow passes"
else
  echo "FAIL: the real workflow was refused"
  failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
  echo "::error::$failures self-test case(s) failed"
  exit 1
fi
echo "all self-test cases passed"
