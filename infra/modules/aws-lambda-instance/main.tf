# One voice-bridge instance in one region: two functions from one package.
#   skill  answers the voice assistant. Its only entry is the Alexa Skills Kit
#          trigger, restricted to one skill id. It has no function URL.
#   link   serves the account-linking endpoints behind a function URL with
#          AWS_IAM auth, invoked only by the edge principal.
# See docs/adr/0001, sections 4, 8 and 12.
#
# Forbidden here by design (enforced by infra/scripts/check-forbidden.sh):
# log groups, parameter values, access keys, KMS keys, API Gateway, Secrets
# Manager, DynamoDB, NAT, ECR, a function URL without IAM auth, an Alexa
# permission without an event source token.

locals {
  ssm_path = coalesce(var.ssm_path_prefix, "/${var.name_prefix}/${var.app_id}")

  functions = {
    skill = {
      reserved_concurrency = var.skill_reserved_concurrency
      timeout              = var.skill_timeout_seconds
      key_types            = var.skill_key_types
      # The Lambda Web Adapter forwards an event that is not an HTTP request (the Alexa event) to this path.
      extra_environment = { AWS_LWA_PASS_THROUGH_PATH = "/events" }
    }
    link = {
      reserved_concurrency = var.link_reserved_concurrency
      timeout              = var.link_timeout_seconds
      key_types            = var.link_key_types
      extra_environment    = {}
    }
  }

  # Official Lambda Web Adapter layer, arm64, zip deployment.
  web_adapter_layer_arn = "arn:aws:lambda:${var.region}:753240598075:layer:LambdaAdapterLayerArm64:${var.web_adapter_layer_version}"

  ssm_arn_prefix = "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.ssm_path}"

  # Environment carries names and locations, never values (ADR section 4).
  # The port the Lambda Web Adapter forwards to and the address the binary listens on are one value.
  listen_port = "8080"

  # Every VB_* name is read by the instance binary (proposal, to be agreed with the Go code of phase 1;
  # docs/ops/aws-setup.md lists them); AWS_* names are the adapter's. Zip package setup per
  # https://github.com/awslabs/aws-lambda-web-adapter: attach the layer, set AWS_LAMBDA_EXEC_WRAPPER to
  # /opt/bootstrap and the handler to the start-up executable.
  environment = {
    AWS_LAMBDA_EXEC_WRAPPER      = "/opt/bootstrap"
    AWS_LWA_PORT                 = local.listen_port
    AWS_LWA_READINESS_CHECK_PATH = "/healthz"
    VB_ADDR                      = ":${local.listen_port}"
    VB_LINK_HOST                 = var.link_host
    VB_PROFILE_PATH              = var.profile_path
    VB_KEY_SOURCE                = "ssm"
    VB_KEY_SSM_PATH              = local.ssm_path
  }

  # Whether an e-mail address was given. Only this boolean is used for count: the address itself is a
  # sensitive value and never reaches a plan or a log (public repository, public Actions logs).
  notify_by_email = nonsensitive(var.alarm_email != "")

  alarm_actions = concat(var.alarm_action_arns, [for t in aws_sns_topic.alarms : t.arn])
}

resource "aws_iam_role" "exec" {
  for_each = local.functions

  permissions_boundary = var.permissions_boundary_arn
  name                 = "${var.name_prefix}-${var.app_id}-${each.key}"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
      Condition = { StringEquals = { "aws:SourceAccount" = var.account_id } }
    }]
  })
  tags = var.tags
}

# One inline policy per role. No managed policy is attached: the managed basic
# execution role would grant log writes, which this design forbids.
resource "aws_iam_role_policy" "exec" {
  for_each = local.functions

  name = "instance-keys-and-no-logs"
  role = aws_iam_role.exec[each.key].id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "ReadOwnKeyTypesOnly"
        Effect = "Allow"
        # The key source makes one call, GetParametersByPath per key type. Both resource forms stay until a
        # real run shows which ARN IAM evaluates for a path without a trailing slash (unverified).
        Action = ["ssm:GetParametersByPath"]
        Resource = flatten([
          for t in each.value.key_types : [
            "${local.ssm_arn_prefix}/${t}",
            "${local.ssm_arn_prefix}/${t}/*",
          ]
        ])
      },
      {
        # Decrypt only through Parameter Store and only for parameters of this
        # path. The AWS-managed key aws/ssm has no editable key policy, so the
        # identity policy is the only place to narrow this.
        Sid      = "DecryptViaSsmForOwnPathOnly"
        Effect   = "Allow"
        Action   = ["kms:Decrypt"]
        Resource = "arn:aws:kms:${var.region}:${var.account_id}:key/*"
        Condition = {
          StringEquals = {
            "kms:ViaService" = "ssm.${var.region}.amazonaws.com"
          }
          StringLike = {
            "kms:EncryptionContext:PARAMETER_ARN" = [for t in each.value.key_types : "${local.ssm_arn_prefix}/${t}/*"]
          }
        }
      },
      {
        Sid      = "DenyLogWrites"
        Effect   = "Deny"
        Action   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
        Resource = "*"
      },
    ]
  })
}

#trivy:ignore:AVD-AWS-0066 X-Ray tracing needs xray:Put* permissions and trace storage; the design relies on built-in function metrics only (ADR section 12).
resource "aws_lambda_function" "this" {
  for_each = local.functions

  function_name = "${var.name_prefix}-${var.app_id}-${each.key}"
  role          = aws_iam_role.exec[each.key].arn

  runtime       = "provided.al2023"
  architectures = ["arm64"]
  handler       = var.handler
  layers        = [local.web_adapter_layer_arn]

  filename         = var.package_path
  source_code_hash = var.package_hash

  memory_size = var.memory_size
  timeout     = each.value.timeout

  reserved_concurrent_executions = each.value.reserved_concurrency

  environment {
    variables = merge(
      local.environment,
      each.value.extra_environment,
      { VB_FUNCTION = each.key, VB_KEY_TYPES = join(",", each.value.key_types) },
    )
  }

  tags = var.tags

  depends_on = [aws_iam_role_policy.exec]
}

# The skill function's one entry: the Alexa Skills Kit trigger, for one skill id. Without
# event_source_token any skill could be pointed at this function, so the token is not optional.
resource "aws_lambda_permission" "alexa" {
  statement_id       = "AllowAlexaSkillsKitForOneSkill"
  function_name      = aws_lambda_function.this["skill"].function_name
  action             = "lambda:InvokeFunction"
  principal          = "alexa-appkit.amazon.com"
  event_source_token = var.skill_id
}

# The link function's one entry: its function URL, with AWS_IAM auth. There is deliberately no URL
# resource for the skill function.
resource "aws_lambda_function_url" "link" {
  function_name      = aws_lambda_function.this["link"].function_name
  authorization_type = "AWS_IAM"
}

# Resource-based policy: the edge principal, and nobody else, may call the URL.
# Both statements are required since October 2025 (push-relay infra, same module shape).
resource "aws_lambda_permission" "edge_url" {
  statement_id           = "AllowEdgeInvokeFunctionUrl"
  function_name          = aws_lambda_function.this["link"].function_name
  action                 = "lambda:InvokeFunctionUrl"
  principal              = var.edge_principal_arn
  function_url_auth_type = "AWS_IAM"
}

resource "aws_lambda_permission" "edge_invoke" {
  statement_id             = "AllowEdgeInvokeViaFunctionUrl"
  function_name            = aws_lambda_function.this["link"].function_name
  action                   = "lambda:InvokeFunction"
  principal                = var.edge_principal_arn
  invoked_via_function_url = true
}

# Exactly two alarms (ADR 0001 decision Q14): Errors on each function. Throttles and invocations are on the
# dashboard only. The Errors metric counts invocations that ended in a function error (crash, timeout, failed
# start). A typed answer is a successful invocation and is not counted.
resource "aws_cloudwatch_metric_alarm" "errors" {
  for_each = local.functions

  alarm_name          = "${var.name_prefix}-${var.app_id}-${each.key}-errors"
  alarm_description   = "Function errors of the ${each.key} function."
  namespace           = "AWS/Lambda"
  metric_name         = "Errors"
  dimensions          = { FunctionName = aws_lambda_function.this[each.key].function_name }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = var.error_threshold
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = local.alarm_actions
  tags                = var.tags
}

# Alarm notifications by e-mail. The address is supplied as a sensitive variable; OpenTofu shows it as
# "(sensitive value)" in plans. The e-mail subscription stays "pending" until the recipient clicks the
# confirmation link AWS mails.
#trivy:ignore:AVD-AWS-0095 SSE needs a customer-managed key for CloudWatch alarms to publish (the AWS-managed alias/aws/sns key policy does not allow it) and customer-managed KMS keys are forbidden (cost, ADR 0001). The topic carries alarm names and states only.
resource "aws_sns_topic" "alarms" {
  count = local.notify_by_email ? 1 : 0

  name = "${var.name_prefix}-${var.app_id}-alarms"
  tags = var.tags
}

resource "aws_sns_topic_subscription" "email" {
  count = local.notify_by_email ? 1 : 0

  topic_arn = aws_sns_topic.alarms[0].arn
  protocol  = "email"
  endpoint  = var.alarm_email
}
