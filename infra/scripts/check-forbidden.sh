#!/usr/bin/env bash
# Fails when OpenTofu code under infra/ declares something ADR 0001 forbids:
#  - services that cost money (API Gateway, Secrets Manager, customer-managed
#    KMS keys, DynamoDB, NAT gateways, ECR, CloudWatch log groups);
#  - anything that would put a key into the state (SSM parameters with values,
#    data sources that read secrets, generated keys, IAM access keys);
#  - managed policy attachments in the instance and edge modules (the managed
#    basic execution role would grant log writes);
#  - a function URL without IAM auth, an Alexa permission without an event
#    source token, a permission for every principal;
#  - long-lived IAM credentials of any kind (access keys, service-specific credentials,
#    signing certificates, login profiles);
#  - a second region (a provider alias, any region name other than eu-west-1 on any
#    line, or a wildcard region in a regional ARN);
#  - a budget or an OIDC provider resource (both belong to the sibling project);
#  - an app name in a module or in the bootstrap;
#  - a 12-digit AWS account id in any tracked file, other than an obvious placeholder (the account id is the
#    repository secret AWS_ACCOUNT_ID; kept out of the files for tidiness, not as a secret).
# Usage: infra/scripts/check-forbidden.sh [infra-dir]
set -euo pipefail

root="${1:-$(cd "$(dirname "$0")/.." && pwd)}"
status=0

forbidden_resources='aws_(api_gateway|apigatewayv2|secretsmanager|kms|dynamodb|nat_gateway|ecr|cloudwatch_log|ssm_parameter|iam_access_key|iam_user_login_profile|iam_service_specific_credential|iam_signing_certificate|eip|budgets_budget|iam_openid_connect_provider)[a-z0-9_]*|random_(password|string|id|uuid|bytes|pet)|tls_private_key'
forbidden_data='aws_(ssm_parameter|ssm_parameters_by_path|secretsmanager)[a-z0-9_]*|aws_kms_(secrets|ciphertext)[a-z0-9_]*'

# Only real declarations: block headers at the start of a line (comments and
# strings inside policies cannot match).
if grep -rEn --include='*.tf' "^[[:space:]]*resource[[:space:]]+\"(${forbidden_resources})\"" "$root"; then
  echo "::error::forbidden resource type declared (see above)"
  status=1
fi
if grep -rEn --include='*.tf' "^[[:space:]]*data[[:space:]]+\"(${forbidden_data})\"" "$root"; then
  echo "::error::forbidden data source declared (see above)"
  status=1
fi
for module in aws-lambda-instance aws-edge-principal; do
  if [ -d "$root/modules/$module" ] && grep -rEn --include='*.tf' "^[[:space:]]*resource[[:space:]]+\"aws_iam_(role|user|group)_policy_attachment\"|\"aws_iam_policy_attachment\"|\"aws_iam_user_group_membership\"" "$root/modules/$module"; then
    echo "::error::managed policy attachment in $module (see above)"
    status=1
  fi
done

# A function URL is IAM-authenticated or it does not exist.
if grep -rEn --include='*.tf' "^[[:space:]]*authorization_type[[:space:]]*=[[:space:]]*\"NONE\"" "$root"; then
  echo "::error::a function URL with authorization_type NONE (see above)"
  status=1
fi

# A resource policy statement never names every principal.
if grep -rEn --include='*.tf' "^[[:space:]]*principal[[:space:]]*=[[:space:]]*\"\\*\"" "$root"; then
  echo "::error::an aws_lambda_permission for every principal (see above)"
  status=1
fi

# An Alexa Skills Kit trigger without event_source_token would answer any skill. The check reads every
# aws_lambda_permission block (top-level blocks end with a closing brace at the start of a line, as
# tofu fmt writes them) and refuses one that mentions Alexa and lacks the token.
while IFS= read -r file; do
  if ! awk -v file="$file" '
    /^resource[[:space:]]+"aws_lambda_permission"/ { inblock = 1; buf = ""; start = FNR }
    inblock { buf = buf $0 "\n" }
    inblock && /^}/ {
      inblock = 0
      if (tolower(buf) ~ /alexa/ && buf !~ /event_source_token/) {
        printf "%s:%d: aws_lambda_permission for Alexa without event_source_token\n", file, start
        bad = 1
      }
    }
    END { exit bad }
  ' "$file"; then
    echo "::error::an Alexa permission without event_source_token (see above)"
    status=1
  fi
done < <(find "$root" -name '*.tf' -type f)

# One region only (ADR 0001, section 1): no provider alias, no other region name, no wildcard region.
if grep -rEn --include='*.tf' "^[[:space:]]*alias[[:space:]]*=" "$root"; then
  echo "::error::a provider alias, which would be a second region (see above)"
  status=1
fi
# Every region-shaped token is checked on its own, so a line that names eu-west-1 and another region fails, and
# so does us-gov-*, cn-* and the other partitions' regions.
regions='(us|eu|ap|sa|ca|me|af|il|mx|cn)(-[a-z]+)+-[0-9]+'
bad_regions="$(grep -rEnoH --include='*.tf' "\\b${regions}\\b" "$root" | awk -F: '$NF != "eu-west-1"' || true)"
if [ -n "$bad_regions" ]; then
  echo "$bad_regions"
  echo "::error::a region other than eu-west-1 is named (see above)"
  status=1
fi
if grep -rEn --include='*.tf' "arn:aws:(lambda|ssm|sns|cloudwatch|kms|logs):\\*:" "$root"; then
  echo "::error::a wildcard region in a regional ARN (see above)"
  status=1
fi

# App names are variables, never conditionals or literals in the generic code.
scan_dirs=()
[ -d "$root/modules" ] && scan_dirs+=("$root/modules")
[ -d "$root/bootstrap" ] && scan_dirs+=("$root/bootstrap")
if [ "${#scan_dirs[@]}" -gt 0 ] && grep -rniE --include='*.tf' 'studyatrium|studylife|mowdeck' "${scan_dirs[@]}"; then
  echo "::error::an app name appears in a module or the bootstrap (see above)"
  status=1
fi

# The AWS account id is kept out of the tracked files for tidiness. It is treated as public (owner decision
# 2026-12-04: AWS does not consider it secret, it is in the early git history, and no security property relies on it
# staying hidden). It is supplied at run time (the repository secret AWS_ACCOUNT_ID, masked by GitHub in the logs).
# Every tracked file of the repository is read when the check runs inside a git work tree (the self-test trees
# are plain directories and are read whole). A 12-digit number that stands alone, as in an ARN or after
# account_id =, must be one of the obvious placeholders below or a public AWS-owned id. The id found is never
# printed, only where it is.
#   753240598075  the official Lambda Web Adapter layer publisher (a public AWS-owned account)
allowed_account_ids=" 000000000000 111111111111 123456789012 999999999999 753240598075 "
# Exactly 12 digits that touch no letter, digit, underscore or hyphen (so not a hash, a UUID or an identifier) and
# are not the start of a decimal fraction or a timestamp such as 202601010000.00. Lookarounds, so two ids that
# are one space apart are both found.
account_id_pattern='(?<![0-9A-Za-z_-])[0-9]{12}(?![0-9A-Za-z_-])(?!\.[0-9])'
# Output lines are "path:line:digits" with a path relative to the scanned root, so the path holds no colon.
account_hits="$(
  if top="$(git -C "$root" rev-parse --show-toplevel 2> /dev/null)"; then
    cd "$top" && git ls-files -z | xargs -0 -r grep -IPnoH -e "$account_id_pattern" || true
  else
    cd "$root" && find . -type f -print0 | xargs -0 -r grep -IPnoH -e "$account_id_pattern" || true
  fi
)"
account_bad=0
while IFS=: read -r path line id; do
  [ -n "$id" ] || continue
  case "$allowed_account_ids" in
    *" $id "*) ;;
    *)
      echo "$path:$line: a 12-digit AWS account id (value not shown)"
      account_bad=1
      ;;
  esac
done <<< "$account_hits"
if [ "$account_bad" -ne 0 ]; then
  status=1
  echo "::error::an AWS account id that is not a placeholder is in a tracked file (see above); keep it in the repository secret AWS_ACCOUNT_ID and in files outside the repository"
fi

if [ "$status" -eq 0 ]; then
  echo "no forbidden resource, data source, attachment, open URL, second region, app name or AWS account id found"
fi
exit "$status"
