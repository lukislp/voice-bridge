# Security properties of one voice-bridge instance. No credentials needed: the
# AWS provider is mocked. Each run name states the claim it protects.

mock_provider "aws" {
  mock_resource "aws_sns_topic" {
    defaults = {
      arn = "arn:aws:sns:eu-west-1:123456789012:voice-bridge-mock-alarms"
    }
  }
  mock_resource "aws_iam_role" {
    defaults = {
      arn = "arn:aws:iam::123456789012:role/mock"
    }
  }
}

variables {
  app_id                   = "example"
  region                   = "eu-west-1"
  account_id               = "123456789012"
  name_prefix              = "voice-bridge"
  profile_path             = "/var/task/profiles/example.json"
  link_host                = "voice.example.invalid"
  skill_id                 = "amzn1.ask.skill.12345678-1234-1234-1234-123456789abc"
  package_path             = "voice-bridge.zip"
  package_hash             = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
  edge_principal_arn       = "arn:aws:iam::123456789012:user/voice-bridge-example-edge"
  permissions_boundary_arn = "arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec"
}

run "the_skill_trigger_is_restricted_to_the_skill_id" {
  command = plan

  assert {
    condition = (
      aws_lambda_permission.alexa.principal == "alexa-appkit.amazon.com"
      && aws_lambda_permission.alexa.action == "lambda:InvokeFunction"
      && aws_lambda_permission.alexa.function_name == "voice-bridge-example-skill"
    )
    error_message = "The skill function must be invocable by the Alexa Skills Kit service principal only."
  }
  assert {
    condition     = aws_lambda_permission.alexa.event_source_token == "amzn1.ask.skill.12345678-1234-1234-1234-123456789abc"
    error_message = "The Alexa trigger must carry event_source_token = the skill id; without it any skill could invoke the function."
  }
  assert {
    condition     = aws_lambda_permission.alexa.event_source_token != null && aws_lambda_permission.alexa.event_source_token != ""
    error_message = "An empty or missing event source token is refused."
  }
}

run "a_different_skill_id_changes_the_token_and_nothing_else" {
  command = plan

  variables {
    skill_id = "amzn1.ask.skill.aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
  }

  assert {
    condition     = aws_lambda_permission.alexa.event_source_token == "amzn1.ask.skill.aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
    error_message = "The token follows the variable."
  }
}

run "a_malformed_skill_id_is_rejected" {
  command = plan

  variables {
    skill_id = "not-a-skill-id"
  }

  expect_failures = [var.skill_id]
}

run "a_wildcard_skill_id_is_rejected" {
  command = plan

  variables {
    skill_id = "*"
  }

  expect_failures = [var.skill_id]
}

run "the_alexa_service_may_invoke_only_the_skill_function_and_nobody_else_may_invoke_it" {
  command = plan

  assert {
    condition = alltrue([
      for p in [aws_lambda_permission.edge_url, aws_lambda_permission.edge_invoke] : p.function_name == "voice-bridge-example-link"
    ])
    error_message = "The edge principal's permissions belong to the link function; the skill function must not name it."
  }
  assert {
    condition = !anytrue([
      for p in [aws_lambda_permission.alexa, aws_lambda_permission.edge_url, aws_lambda_permission.edge_invoke] :
      p.principal == "*" || p.principal == "arn:aws:iam::123456789012:root"
    ])
    error_message = "No permission may name every principal or the account root."
  }
}

run "only_the_link_function_has_a_function_url_and_it_requires_iam_auth" {
  command = plan

  assert {
    condition     = aws_lambda_function_url.link.authorization_type == "AWS_IAM"
    error_message = "The function URL must use AWS_IAM auth; NONE would make it public."
  }
  assert {
    condition     = aws_lambda_function_url.link.function_name == "voice-bridge-example-link"
    error_message = "The one function URL belongs to the link function; the skill function has none."
  }
}

run "execution_roles_deny_log_writes" {
  command = plan

  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : anytrue([
        for s in jsondecode(p.policy).Statement :
        s.Effect == "Deny"
        && toset(s.Action) == toset(["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"])
        && s.Resource == "*"
      ])
    ])
    error_message = "Every execution role must explicitly deny logs:CreateLogGroup, CreateLogStream and PutLogEvents on *."
  }
  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : !anytrue([
        for s in jsondecode(p.policy).Statement :
        s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "logs:") || a == "*"])
      ])
    ])
    error_message = "No execution role may allow any logs action or a wildcard action."
  }
  assert {
    condition     = length(aws_iam_role_policy.exec) == 2
    error_message = "One inline policy per function and nothing attached: no managed basic execution role, which would grant log writes."
  }
}

run "execution_roles_read_only_their_instance_path" {
  command = plan

  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        alltrue([for r in flatten([s.Resource]) : startswith(r, "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/")])
        if s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "ssm:")])
      ])
    ])
    error_message = "SSM read access must be limited to sub-paths of the instance's own parameter path in this region and account."
  }
  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        !contains(flatten([s.Resource]), "*")
        if s.Effect == "Allow"
      ])
    ])
    error_message = "No Allow statement may use the bare wildcard resource."
  }
  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        s.Condition.StringEquals["kms:ViaService"] == "ssm.eu-west-1.amazonaws.com"
        && alltrue([for a in flatten([s.Condition.StringLike["kms:EncryptionContext:PARAMETER_ARN"]]) : startswith(a, "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/")])
        if s.Effect == "Allow" && contains(flatten([s.Action]), "kms:Decrypt")
      ])
    ])
    error_message = "kms:Decrypt must be limited to calls through SSM for parameters under the instance's own path."
  }
}

run "the_skill_function_reads_only_the_token_key" {
  command = plan

  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.exec["skill"].policy).Statement :
      [for r in flatten([s.Resource]) : r if endswith(r, "/*")] if s.Effect == "Allow" && s.Sid == "ReadOwnKeyTypesOnly"
    ])) == toset(["arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/token/*"])
    error_message = "The skill function reads the token key and nothing else (ADR 0001, section 4)."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.exec["skill"].policy).Statement :
      anytrue([for r in flatten([s.Resource]) : strcontains(r, "/link") || strcontains(r, "/client-secret")])
      if s.Effect == "Allow" && s.Sid != "DecryptViaSsmForOwnPathOnly"
    ])
    error_message = "The skill function must not be able to read the link key or the client secret."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.exec["skill"].policy).Statement :
      anytrue([for r in flatten([s.Condition.StringLike["kms:EncryptionContext:PARAMETER_ARN"]]) : strcontains(r, "/link") || strcontains(r, "/client-secret")])
      if s.Effect == "Allow" && s.Sid == "DecryptViaSsmForOwnPathOnly"
    ])
    error_message = "The skill function must not be able to decrypt the link key or the client secret either."
  }
}

run "the_link_function_reads_link_token_and_client_secret" {
  command = plan

  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.exec["link"].policy).Statement :
      [for r in flatten([s.Resource]) : r if endswith(r, "/*")] if s.Effect == "Allow" && s.Sid == "ReadOwnKeyTypesOnly"
      ])) == toset([
      "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/link/*",
      "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/token/*",
      "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/client-secret/*",
    ])
    error_message = "The link function reads the link key, the token key and the client secret and nothing else."
  }
  assert {
    condition     = one(aws_lambda_function.this["skill"].environment).variables["VB_KEY_TYPES"] == "token" && one(aws_lambda_function.this["link"].environment).variables["VB_KEY_TYPES"] == "link,token,client-secret"
    error_message = "Each function is told its own key types, as names only."
  }
}

run "neither_function_can_read_another_apps_path" {
  command = plan

  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        alltrue([for r in flatten([s.Resource]) : startswith(r, "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example/")])
        if s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "ssm:")])
      ])
    ])
    error_message = "A path of another app (for example /voice-bridge/other/...) must not be readable; the prefix match includes the trailing slash so /voice-bridge/example2 does not match either."
  }
}

run "path_prefix_override_is_the_only_readable_path" {
  command = plan

  variables {
    ssm_path_prefix = "/custom/place"
  }

  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        alltrue([for r in flatten([s.Resource]) : startswith(r, "arn:aws:ssm:eu-west-1:123456789012:parameter/custom/place/")])
        if s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "ssm:")])
      ])
    ])
    error_message = "With an overridden path, SSM access must follow it and nothing else."
  }
}

run "every_execution_role_carries_the_permissions_boundary" {
  command = plan

  assert {
    condition     = alltrue([for r in aws_iam_role.exec : r.permissions_boundary == "arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec"])
    error_message = "Every execution role must carry the boundary; the deploy role may only create roles that do."
  }
}

run "execution_roles_are_assumable_by_the_lambda_service_of_this_account_only" {
  command = plan

  assert {
    condition = alltrue([
      for r in aws_iam_role.exec : (
        length(jsondecode(r.assume_role_policy).Statement) == 1
        && jsondecode(r.assume_role_policy).Statement[0].Effect == "Allow"
        && jsondecode(r.assume_role_policy).Statement[0].Action == "sts:AssumeRole"
        && jsondecode(r.assume_role_policy).Statement[0].Principal == { Service = "lambda.amazonaws.com" }
        && jsondecode(r.assume_role_policy).Statement[0].Condition == { StringEquals = { "aws:SourceAccount" = "123456789012" } }
      )
    ])
    error_message = "An execution role must trust only the Lambda service, from this account, in one statement."
  }
}

run "reserved_concurrency_is_optional_and_separate_per_function" {
  command = plan

  variables {
    skill_reserved_concurrency = 2
    link_reserved_concurrency  = 5
  }

  assert {
    condition     = aws_lambda_function.this["skill"].reserved_concurrent_executions == 2 && aws_lambda_function.this["link"].reserved_concurrent_executions == 5
    error_message = "Reserved concurrency must be separate per function."
  }
}

run "without_a_reservation_no_reservation_is_asked_for" {
  command = plan

  assert {
    condition     = alltrue([for f in aws_lambda_function.this : f.reserved_concurrent_executions == null || f.reserved_concurrent_executions == -1])
    error_message = "ADR 0001, section 12: no reservation when the account quota does not allow it."
  }
}

run "reserved_concurrency_zero_is_rejected" {
  command = plan

  variables {
    link_reserved_concurrency = 0
  }

  expect_failures = [var.link_reserved_concurrency]
}

run "only_the_edge_principal_may_invoke_the_link_function_through_the_url" {
  command = plan

  assert {
    condition = (
      aws_lambda_permission.edge_url.principal == "arn:aws:iam::123456789012:user/voice-bridge-example-edge"
      && aws_lambda_permission.edge_url.action == "lambda:InvokeFunctionUrl"
      && aws_lambda_permission.edge_url.function_url_auth_type == "AWS_IAM"
    )
    error_message = "The InvokeFunctionUrl permission must name the edge principal and AWS_IAM."
  }
  assert {
    condition = (
      aws_lambda_permission.edge_invoke.principal == "arn:aws:iam::123456789012:user/voice-bridge-example-edge"
      && aws_lambda_permission.edge_invoke.action == "lambda:InvokeFunction"
      && aws_lambda_permission.edge_invoke.invoked_via_function_url == true
    )
    error_message = "The InvokeFunction permission must name the edge principal and be limited to function URL calls."
  }
}

run "environment_carries_names_not_values" {
  command = plan

  assert {
    condition = toset(keys(one(aws_lambda_function.this["link"].environment).variables)) == toset([
      "AWS_LAMBDA_EXEC_WRAPPER", "AWS_LWA_PORT", "AWS_LWA_READINESS_CHECK_PATH",
      "VB_ADDR", "VB_LINK_HOST", "VB_PROFILE_PATH", "VB_KEY_SOURCE", "VB_KEY_SSM_PATH", "VB_FUNCTION", "VB_KEY_TYPES",
    ])
    error_message = "The link function's environment must hold exactly the known name/location variables; a new variable needs a deliberate test change."
  }
  assert {
    condition = toset(keys(one(aws_lambda_function.this["skill"].environment).variables)) == toset([
      "AWS_LAMBDA_EXEC_WRAPPER", "AWS_LWA_PORT", "AWS_LWA_READINESS_CHECK_PATH", "AWS_LWA_PASS_THROUGH_PATH",
      "VB_ADDR", "VB_LINK_HOST", "VB_PROFILE_PATH", "VB_KEY_SOURCE", "VB_KEY_SSM_PATH", "VB_FUNCTION", "VB_KEY_TYPES",
    ])
    error_message = "The skill function's environment is the same plus the adapter's pass-through path for the Alexa event."
  }
  assert {
    condition     = alltrue([for f in aws_lambda_function.this : one(f.environment).variables["VB_KEY_SSM_PATH"] == "/voice-bridge/example"])
    error_message = "The key location must be a path, not key material."
  }
  assert {
    condition     = one(aws_lambda_function.this["skill"].environment).variables["AWS_LWA_PASS_THROUGH_PATH"] == "/events" && one(aws_lambda_function.this["skill"].environment).variables["VB_FUNCTION"] == "skill" && one(aws_lambda_function.this["link"].environment).variables["VB_FUNCTION"] == "link"
    error_message = "The Alexa event reaches the binary on the adapter's pass-through path, and each function knows its mode."
  }
}

run "runtime_is_arm64_provided_al2023_with_the_official_adapter_layer" {
  command = plan

  assert {
    condition     = alltrue([for f in aws_lambda_function.this : f.runtime == "provided.al2023"])
    error_message = "Functions must run the provided.al2023 runtime."
  }
  assert {
    condition     = alltrue([for f in aws_lambda_function.this : toset(f.architectures) == toset(["arm64"])])
    error_message = "Functions must be arm64."
  }
  assert {
    condition     = alltrue([for f in aws_lambda_function.this : toset(f.layers) == toset(["arn:aws:lambda:eu-west-1:753240598075:layer:LambdaAdapterLayerArm64:30"])])
    error_message = "Functions must use the official arm64 Lambda Web Adapter layer."
  }
  assert {
    condition     = alltrue([for f in aws_lambda_function.this : one(f.environment).variables["AWS_LAMBDA_EXEC_WRAPPER"] == "/opt/bootstrap"])
    error_message = "The Web Adapter needs AWS_LAMBDA_EXEC_WRAPPER=/opt/bootstrap."
  }
  assert {
    condition     = alltrue([for f in aws_lambda_function.this : f.memory_size == 128])
    error_message = "ADR 0001, section 12: 128 MB."
  }
  assert {
    condition     = aws_lambda_function.this["skill"].timeout == 7 && aws_lambda_function.this["link"].timeout == 10
    error_message = "ADR 0001, section 12: timeout 7 s (skill) and 10 s (link; the profile's link budget of 8.5 s answers inside it)."
  }
  assert {
    condition     = aws_lambda_function.this["skill"].filename == aws_lambda_function.this["link"].filename
    error_message = "One package serves both functions."
  }
}

run "a_skill_timeout_beyond_what_alexa_waits_is_rejected" {
  command = plan

  variables {
    skill_timeout_seconds = 30
  }

  expect_failures = [var.skill_timeout_seconds]
}

run "environment_has_what_the_binary_requires" {
  command = plan

  assert {
    condition = alltrue([
      for f in aws_lambda_function.this :
      one(f.environment).variables["VB_LINK_HOST"] == "voice.example.invalid"
      && one(f.environment).variables["VB_KEY_SOURCE"] == "ssm"
      && one(f.environment).variables["VB_PROFILE_PATH"] == "/var/task/profiles/example.json"
    ])
    error_message = "The binary requires its link host, profile path and key source; the cloud key source is the only one a function may use."
  }
  assert {
    condition = alltrue([
      for f in aws_lambda_function.this :
      one(f.environment).variables["AWS_LWA_PORT"] == "8080" && one(f.environment).variables["VB_ADDR"] == ":8080"
    ])
    error_message = "The port the Lambda Web Adapter forwards to and the address the binary listens on must be one value."
  }
  assert {
    condition = alltrue([
      for f in aws_lambda_function.this : alltrue([
        for k in keys(one(f.environment).variables) : startswith(k, "VB_") || startswith(k, "AWS_LWA_") || k == "AWS_LAMBDA_EXEC_WRAPPER"
      ])
    ])
    error_message = "Every variable carries the prefix VB_ (the binary) or is one of the adapter's."
  }
}

run "execution_roles_may_only_call_get_parameters_by_path" {
  command = plan

  assert {
    condition = alltrue([
      for p in aws_iam_role_policy.exec : alltrue([
        for s in jsondecode(p.policy).Statement :
        toset(flatten([s.Action])) == toset(["ssm:GetParametersByPath"])
        if s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "ssm:")])
      ])
    ])
    error_message = "The key source makes one call; the role may allow ssm:GetParametersByPath and no other SSM action."
  }
}

run "a_link_host_that_clients_cannot_use_is_rejected" {
  command = plan

  variables {
    link_host = "Voice.Example.Org"
  }

  expect_failures = [var.link_host]
}

run "the_default_port_in_the_link_host_is_rejected" {
  command = plan

  variables {
    link_host = "voice.example.org:443"
  }

  expect_failures = [var.link_host]
}

run "a_host_with_a_path_or_scheme_is_rejected" {
  command = plan

  variables {
    link_host = "https://voice.example.org/"
  }

  expect_failures = [var.link_host]
}

run "exactly_two_errors_alarms_and_nothing_else" {
  command = plan

  assert {
    condition     = output.alarm_count == 2 && length(aws_cloudwatch_metric_alarm.errors) == 2
    error_message = "ADR 0001, decision Q14: one Errors alarm per function, two in total (the account's free quota is 10)."
  }
  assert {
    condition = alltrue([
      for a in values(aws_cloudwatch_metric_alarm.errors) :
      a.metric_name == "Errors" && a.namespace == "AWS/Lambda" && a.statistic == "Sum" && a.period == 300 && a.evaluation_periods == 1
      && a.threshold == 3 && a.comparison_operator == "GreaterThanOrEqualToThreshold" && a.treat_missing_data == "notBreaching"
    ])
    error_message = "Errors: sum >= 3 within 5 minutes, missing data not breaching."
  }
  assert {
    condition     = toset(keys(aws_cloudwatch_metric_alarm.errors)) == toset(["skill", "link"])
    error_message = "One alarm on each function."
  }
  assert {
    condition     = aws_cloudwatch_metric_alarm.errors["skill"].alarm_name == "voice-bridge-example-skill-errors" && aws_cloudwatch_metric_alarm.errors["link"].alarm_name == "voice-bridge-example-link-errors"
    error_message = "Alarm names follow prefix, app, function and kind, so the deploy role's name scope covers them."
  }
}

run "no_topic_and_no_subscription_without_an_address" {
  command = plan

  assert {
    condition     = length(aws_sns_topic.alarms) == 0 && length(aws_sns_topic_subscription.email) == 0
    error_message = "An empty alarm_email must create no topic and no subscription."
  }
  assert {
    condition     = alltrue([for a in values(aws_cloudwatch_metric_alarm.errors) : length(a.alarm_actions) == 0])
    error_message = "Without an address the alarms only change state."
  }
}

run "an_address_creates_one_topic_and_one_email_subscription_that_the_alarms_notify" {
  command = plan

  variables {
    alarm_email = "alerts@example.invalid"
  }

  assert {
    condition     = length(aws_sns_topic.alarms) == 1 && length(aws_sns_topic_subscription.email) == 1
    error_message = "One topic and one subscription."
  }
  assert {
    condition     = aws_sns_topic.alarms[0].name == "voice-bridge-example-alarms" && aws_sns_topic_subscription.email[0].protocol == "email"
    error_message = "The subscription must be an e-mail subscription on the instance's topic."
  }
  assert {
    condition     = alltrue([for a in values(aws_cloudwatch_metric_alarm.errors) : length(a.alarm_actions) == 1])
    error_message = "Every alarm must notify the topic."
  }
}

run "a_malformed_alarm_address_is_rejected" {
  command = plan

  variables {
    alarm_email = "not-an-address"
  }

  expect_failures = [var.alarm_email]
}
