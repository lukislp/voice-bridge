#!/usr/bin/env bash
# Proves that infra/scripts/check-forbidden.sh refuses what it claims to refuse. Each case writes a small
# OpenTofu file into a throwaway infra tree, runs the check on it and expects a failure; the last case
# runs the check on a clean tree and on the real infra directory and expects success.
# Usage: infra/scripts/check-forbidden-selftest.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
check="$here/check-forbidden.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# expect_refused NAME RELATIVE_FILE CONTENT: the check must fail on a tree that holds only this file.
expect_refused() {
  local name="$1" file="$2" content="$3" tree
  tree="$(mktemp -d -p "$work")"
  mkdir -p "$tree/$(dirname "$file")"
  printf '%s\n' "$content" > "$tree/$file"
  if bash "$check" "$tree" > /dev/null 2>&1; then
    echo "FAIL: not refused: $name"
    failures=$((failures + 1))
  else
    echo "ok: refused: $name"
  fi
}

expect_refused "function URL without IAM auth" modules/m/main.tf \
  'resource "aws_lambda_function_url" "x" {
  authorization_type = "NONE"
}'

expect_refused "Alexa permission without event_source_token" modules/m/main.tf \
  'resource "aws_lambda_permission" "alexa" {
  principal = "alexa-appkit.amazon.com"
  action    = "lambda:InvokeFunction"
}'

expect_refused "Alexa principal behind a variable, without the token" modules/m/main.tf \
  'resource "aws_lambda_permission" "skill" {
  principal = local.alexa_principal
  action    = "lambda:InvokeFunction"
}'

expect_refused "permission for every principal" modules/m/main.tf \
  'resource "aws_lambda_permission" "all" {
  principal = "*"
  action    = "lambda:InvokeFunction"
}'

expect_refused "second region through a provider alias" live/app/providers.tf \
  'provider "aws" {
  alias  = "other"
  region = var.region
}'

expect_refused "another region name" live/app/main.tf \
  'locals {
  r = "eu-central-1"
}'

expect_refused "eu-west-1 and another region on one line" live/app/main.tf \
  'locals {
  r = "eu-west-1,eu-central-1"
}'

expect_refused "a GovCloud region" live/app/main.tf \
  'locals {
  r = "us-gov-west-1"
}'

expect_refused "a China region" live/app/main.tf \
  'locals {
  r = "cn-north-1"
}'

expect_refused "IAM service-specific credential" modules/m/main.tf \
  'resource "aws_iam_service_specific_credential" "x" {
}'

expect_refused "IAM signing certificate" modules/m/main.tf \
  'resource "aws_iam_signing_certificate" "x" {
}'

expect_refused "wildcard region in a regional ARN" modules/m/main.tf \
  'locals {
  a = "arn:aws:lambda:*:123456789012:function:x"
}'

expect_refused "API Gateway" modules/m/main.tf \
  'resource "aws_apigatewayv2_api" "x" {
}'

expect_refused "log group" modules/m/main.tf \
  'resource "aws_cloudwatch_log_group" "x" {
}'

expect_refused "SSM parameter with a value" modules/m/main.tf \
  'resource "aws_ssm_parameter" "x" {
}'

expect_refused "SSM parameter data source" modules/m/main.tf \
  'data "aws_ssm_parameter" "x" {
}'

expect_refused "IAM access key" modules/m/main.tf \
  'resource "aws_iam_access_key" "x" {
}'

expect_refused "budget" bootstrap/main.tf \
  'resource "aws_budgets_budget" "x" {
}'

expect_refused "OIDC provider resource" modules/m/main.tf \
  'resource "aws_iam_openid_connect_provider" "x" {
}'

expect_refused "managed policy attachment in the instance module" modules/aws-lambda-instance/main.tf \
  'resource "aws_iam_role_policy_attachment" "x" {
}'

expect_refused "app name in a module" modules/m/main.tf \
  '# serves studyatrium
locals {
}'

# AWS account ids. The test id is assembled here so that this file itself holds no 12-digit number that is not a
# placeholder (the check reads every tracked file, this one included).
fake_id="$(printf '%s%s' 4242 42424242)"

expect_refused "account id in a tfvars file" live/app/example.tfvars \
  "account_id = \"$fake_id\""

expect_refused "account id in an ARN in a document" docs/ops/setup.md \
  "Check arn:aws:iam::$fake_id:oidc-provider/token.actions.githubusercontent.com first."

expect_refused "account id on a command line in a document" docs/ops/setup.md \
  "aws budgets describe-budgets --account-id $fake_id"

expect_refused "account id at the end of a sentence" docs/ops/setup.md \
  "The account is $fake_id."

expect_refused "account id in a workflow" .github/workflows/x.yml \
  "        TF_VAR_account_id: \"$fake_id\""

# A clean tree passes, and so does the real one.
clean="$(mktemp -d -p "$work")"
mkdir -p "$clean/modules/m" "$clean/docs" "$clean/tools"
# Placeholders, a public AWS-owned id, timestamps, UUIDs and hashes are not account ids.
printf '%s\n' \
  'account_id = "000000000000"' \
  'arn:aws:iam::123456789012:role/example' \
  'layer arn:aws:lambda:eu-west-1:753240598075:layer:LambdaAdapterLayerArm64:*' \
  'touch -h -t 202601010000.00 file' \
  'skill_id = "amzn1.ask.skill.00000000-0000-0000-0000-000000000000"' \
  'sha256:838dcc90063569a0448120554591a1d6c4a4ffe11babf048908793154ab86ade' \
  > "$clean/docs/placeholders.md"
printf '%s\n' 'resource "aws_lambda_permission" "alexa" {
  principal          = "alexa-appkit.amazon.com"
  event_source_token = var.skill_id
}' > "$clean/modules/m/main.tf"
if bash "$check" "$clean" > /dev/null 2>&1; then
  echo "ok: a clean tree passes"
else
  echo "FAIL: a clean tree was refused"
  failures=$((failures + 1))
fi
if bash "$check" "$(cd "$here/.." && pwd)" > /dev/null 2>&1; then
  echo "ok: the real infra directory passes"
else
  echo "FAIL: the real infra directory was refused"
  failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
  echo "::error::$failures self-test case(s) failed"
  exit 1
fi
echo "all self-test cases passed"
