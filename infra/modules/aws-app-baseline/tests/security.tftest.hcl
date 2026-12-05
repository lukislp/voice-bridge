# Security properties of the app-scoped baseline. Applied against a mocked
# provider, so ARNs inside the policies are resolved and can be inspected.
# The account's GitHub OIDC provider is read as a data source, so it is mocked too.

mock_provider "aws" {
  mock_resource "aws_iam_role" {
    defaults = {
      arn = "arn:aws:iam::123456789012:role/voice-bridge-deploy"
    }
  }
  mock_data "aws_iam_openid_connect_provider" {
    defaults = {
      arn = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
    }
  }
  mock_resource "aws_iam_policy" {
    defaults = {
      arn = "arn:aws:iam::123456789012:policy/mock"
    }
  }
  mock_resource "aws_s3_bucket" {
    defaults = {
      arn = "arn:aws:s3:::example-state-bucket"
    }
  }
}

# The mock gives every role the deploy role's ARN; the plan role gets its own so the tests can tell them apart.
override_resource {
  target = aws_iam_role.plan
  values = {
    arn = "arn:aws:iam::123456789012:role/voice-bridge-plan"
  }
}

variables {
  account_id                  = "123456789012"
  region                      = "eu-west-1"
  name_prefix                 = "voice-bridge"
  github_owner                = "example-owner"
  github_repository           = "example-repo"
  github_repository_id        = "1476774620"
  github_owner_id             = "155678024"
  state_bucket_name           = "example-state-bucket"
  state_access_principal_arns = ["arn:aws:iam::123456789012:role/owner-admin"]
}

run "deploy_role_trust_is_pinned_to_repository_id_owner_id_and_environment" {
  command = apply

  assert {
    condition = (
      jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:example-owner@155678024/example-repo@1476774620:environment:production"
      && jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:aud"] == "sts.amazonaws.com"
    )
    error_message = "The trust policy must pin the immutable subject (owner id, repository id, protected environment) and the audience."
  }
  assert {
    condition     = toset(keys(jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition)) == toset(["StringEquals"]) && toset(keys(jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals)) == toset(["token.actions.githubusercontent.com:sub", "token.actions.githubusercontent.com:aud"])
    error_message = "The trust policy must hold exactly the subject and audience conditions, compared with StringEquals."
  }
  assert {
    condition     = length(jsondecode(aws_iam_role.deploy.assume_role_policy).Statement) == 1 && jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Action == "sts:AssumeRoleWithWebIdentity"
    error_message = "The role must be assumable only through web identity, by one statement."
  }
  assert {
    condition     = jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Principal.Federated == data.aws_iam_openid_connect_provider.github.arn
    error_message = "Only the GitHub OIDC provider of this account may be the federated principal."
  }
  assert {
    condition     = alltrue([for k, v in jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals : v != "" && !can(regex("\\*", v))])
    error_message = "Trust conditions must be exact values, no wildcard and no empty value."
  }
}

run "the_oidc_provider_is_read_never_created" {
  command = apply

  assert {
    condition     = data.aws_iam_openid_connect_provider.github.url == "https://token.actions.githubusercontent.com"
    error_message = "The baseline must read the account's existing GitHub OIDC provider by its URL; an account has one per URL and another project owns it."
  }
  assert {
    condition     = output.oidc_provider_arn == "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
    error_message = "The output names the provider that was read."
  }
}

run "no_budget_and_no_provider_resource_in_this_baseline" {
  command = apply

  # Resource types cannot be enumerated in a test; the forbidden-resource script (infra/scripts/check-forbidden.sh)
  # refuses aws_budgets_budget and aws_iam_openid_connect_provider resources. Here the observable part: the
  # deploy policy names no budget action.
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      anytrue([for a in flatten([s.Action]) : startswith(a, "budgets:")])
    ])
    error_message = "The account budget belongs to the sibling project; this deploy role must not touch budgets."
  }
}

run "deploy_role_cannot_read_key_parameters" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny"
      && toset(flatten([s.Action])) == toset(["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"])
      && toset(flatten([s.Resource])) == toset(["arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge", "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/*"])
    ])
    error_message = "The deploy role must be explicitly denied ssm:GetParameter* on the key path prefix and below."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && flatten([s.Action]) == ["kms:Decrypt"] && s.Condition.StringLike["kms:ViaService"] == "ssm.*.amazonaws.com"
    ])
    error_message = "The deploy role must be explicitly denied kms:Decrypt through SSM."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "ssm:") || startswith(a, "kms:") || a == "*" || endswith(a, ":*")])
    ])
    error_message = "The deploy role must not be allowed any ssm or kms action, nor a wildcard action."
  }
}

run "deploy_role_cannot_create_access_keys" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && contains(flatten([s.Action]), "iam:CreateAccessKey")
    ])
    error_message = "The Worker's access key is created outside the state; the deploy role must be denied iam:CreateAccessKey."
  }
}

run "deploy_role_resources_are_scoped_to_the_prefix_and_the_region" {
  command = apply

  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : r != "*"])
      if s.Effect == "Allow" && s.Sid != "DescribeAlarms"
    ])
    error_message = "Only DescribeAlarms (no resource-level support) may use the wildcard resource in an Allow."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      alltrue([
        for r in flatten([s.Resource]) :
        can(regex("^arn:aws:(lambda|ssm|sns|cloudwatch|kms):eu-west-1:123456789012:", r))
        || startswith(r, "arn:aws:cloudwatch::123456789012:dashboard/")
        || startswith(r, "arn:aws:lambda:eu-west-1:753240598075:layer:")
      ])
      if anytrue([for r in flatten([s.Resource]) : can(regex("^arn:aws:(lambda|ssm|sns|cloudwatch|kms):", r))])
    ])
    error_message = "Every regional ARN must name eu-west-1 and the account; there is no wildcard region and no second region."
  }
}

run "deploy_role_iam_scope_is_the_prefix_and_never_another_projects_prefix" {
  command = apply

  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : startswith(r, "arn:aws:iam::123456789012:role/voice-bridge-") || startswith(r, "arn:aws:iam::123456789012:user/voice-bridge-")])
      if s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "iam:") && a != "iam:PassRole"])
    ])
    error_message = "Every iam Allow must stay on roles and users under this prefix."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      anytrue([for r in flatten([s.Resource]) : strcontains(r, "push-relay")])
    ])
    error_message = "This deploy role must not be able to reach the sibling project's roles, users or resources."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : r != "*" ? strcontains(r, "voice-bridge") || strcontains(r, "state-bucket") || strcontains(r, "oidc-provider") || strcontains(r, "deploy") || strcontains(r, "layer:LambdaAdapterLayerArm64") : true])
      if s.Effect == "Allow"
    ])
    error_message = "Every Allow resource must belong to this repository: its prefix, its state bucket or the official adapter layer."
  }
}

run "deploy_role_cannot_modify_itself" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && s.Resource == aws_iam_role.deploy.arn
      && alltrue([for a in ["iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:DeleteRole", "iam:TagRole", "iam:AttachRolePolicy", "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "The deploy role must be explicitly denied every IAM mutation of its own role."
  }
}

run "deploy_role_cannot_modify_the_oidc_provider" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && s.Resource == data.aws_iam_openid_connect_provider.github.arn
      && alltrue([for a in ["iam:DeleteOpenIDConnectProvider", "iam:UpdateOpenIDConnectProviderThumbprint", "iam:AddClientIDToOpenIDConnectProvider", "iam:RemoveClientIDFromOpenIDConnectProvider"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "The deploy role must be explicitly denied changes to the GitHub OIDC provider it did not create."
  }
}

run "deploy_role_cannot_create_or_change_a_role_or_user_without_the_boundary" {
  command = apply

  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      !anytrue([for a in flatten([s.Action]) : contains(["iam:CreateRole", "iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:CreateUser", "iam:PutUserPolicy", "iam:DeleteUserPolicy"], a)])
      || can(s.Condition.StringEquals["iam:PermissionsBoundary"])
      if s.Effect == "Allow"
    ])
    error_message = "Every Allow of iam:CreateRole/CreateUser/PutRolePolicy/PutUserPolicy (and their siblings) must carry an iam:PermissionsBoundary condition."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && contains(flatten([s.Action]), "iam:CreateRole") && try(s.Condition.StringEquals["iam:PermissionsBoundary"] == "arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec", false)
      ]) && anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && contains(flatten([s.Action]), "iam:CreateUser") && try(s.Condition.StringEquals["iam:PermissionsBoundary"] == "arn:aws:iam::123456789012:policy/voice-bridge-boundary-edge", false)
    ])
    error_message = "Roles must be created with the execution boundary and users with the edge boundary, not the other way round."
  }
}

run "deploy_role_cannot_attach_managed_policies" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && alltrue([for a in ["iam:AttachRolePolicy", "iam:AttachUserPolicy", "iam:AttachGroupPolicy"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "Attaching managed policies must be denied outright."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "iam:Attach")])
    ])
    error_message = "No Allow may name an Attach action."
  }
}

run "deploy_role_cannot_remove_or_replace_a_boundary" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && s.Resource == "*" && alltrue([for a in ["iam:DeleteRolePermissionsBoundary", "iam:DeleteUserPermissionsBoundary"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "Removing any boundary must be denied."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && contains(flatten([s.Action]), "iam:PutRolePermissionsBoundary") && try(s.Condition.StringNotEquals["iam:PermissionsBoundary"] == "arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec", false)
      ]) && anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && contains(flatten([s.Action]), "iam:PutUserPermissionsBoundary") && try(s.Condition.StringNotEquals["iam:PermissionsBoundary"] == "arn:aws:iam::123456789012:policy/voice-bridge-boundary-edge", false)
    ])
    error_message = "Replacing a boundary with a different policy must be denied."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && toset(flatten([s.Resource])) == toset(["arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec", "arn:aws:iam::123456789012:policy/voice-bridge-boundary-edge"]) && contains(flatten([s.Action]), "iam:CreatePolicyVersion") && contains(flatten([s.Action]), "iam:DeletePolicy")
    ])
    error_message = "Changing or deleting the boundary policies themselves must be denied."
  }
}

run "deploy_role_cannot_create_function_urls_without_iam_auth" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && contains(flatten([s.Action]), "lambda:CreateFunctionUrlConfig") && contains(flatten([s.Action]), "lambda:UpdateFunctionUrlConfig") && try(s.Condition.StringNotEquals["lambda:FunctionUrlAuthType"] == "AWS_IAM", false)
    ])
    error_message = "A function URL without AWS_IAM auth must be impossible to create or switch to."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Sid == "DenyFunctionUrlsWithoutIamAuth" && try(s.Condition.Null["lambda:FunctionUrlAuthType"] == "false", false)
    ])
    error_message = "The deny must apply only when the request names an auth type (Null false): an update that does not touch the auth type must not be refused."
  }
}

run "deploy_role_cannot_assume_the_roles_it_manages" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && s.Action == ["sts:AssumeRole"] && s.Resource == "arn:aws:iam::123456789012:role/voice-bridge-*"
    ])
    error_message = "The deploy role must be denied sts:AssumeRole on every role of the prefix, or a role it creates could be used to read keys."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "sts:")])
    ])
    error_message = "No Allow of the deploy role may name an sts action."
  }
}

run "execution_boundary_denies_key_reads_outside_a_running_function" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement :
      s.Sid == "DenyReadingKeysOutsideAFunction" && s.Effect == "Deny" && s.Resource == "*"
      && toset(s.Action) == toset(["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"])
      && s.Condition.Null["lambda:SourceFunctionArn"] == "true"
    ])
    error_message = "Reading SSM parameters must be denied whenever lambda:SourceFunctionArn is absent: the credentials are then not those of a running function."
  }
  assert {
    condition     = !anytrue([for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement : s.Effect == "Deny" && contains(flatten([s.Action]), "kms:Decrypt")])
    error_message = "The execution boundary has no kms:Decrypt deny: the decrypt happens inside the denied GetParameter calls, and a separate deny could break the functions' own reads if the call SSM makes to KMS does not carry the source function ARN."
  }
}

run "the_execution_boundary_binds_neither_the_deploy_role_nor_the_rotation_roles" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition     = aws_iam_role.deploy.permissions_boundary == null
    error_message = "The deploy role must not carry the execution boundary."
  }
  assert {
    condition     = aws_iam_role.rotate["example-app"].permissions_boundary == null
    error_message = "A rotation role must not carry the execution boundary: it needs to write key parameters, which a read-only boundary would remove."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Allow" && s.Sid == "StageAndRetireRotatingKeys" && contains(s.Action, "ssm:PutParameter") && contains(s.Action, "ssm:DeleteParameter")
    ])
    error_message = "The rotation role keeps its SSM write access."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Allow" && s.Sid == "ListKeyMetadata" && s.Action == ["ssm:DescribeParameters"]
    ])
    error_message = "The rotation role keeps its metadata listing."
  }
}

run "deploy_role_may_grant_function_permissions_only_to_alexa_and_edge_users" {
  command = apply

  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && contains(flatten([s.Action]), "lambda:AddPermission") && s.Sid != "AddPermissionsForAlexaAndEdgeUsersOnly"
    ])
    error_message = "lambda:AddPermission may appear in one Allow only, the one with the principal condition."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Sid == "AddPermissionsForAlexaAndEdgeUsersOnly" && s.Effect == "Allow" && s.Action == ["lambda:AddPermission"]
      && toset(s.Condition.StringLike["lambda:Principal"]) == toset(["alexa-appkit.amazon.com", "arn:aws:iam::123456789012:user/voice-bridge-*"])
      && s.Resource == "arn:aws:lambda:eu-west-1:123456789012:function:voice-bridge-*"
    ])
    error_message = "A resource policy may name only the Alexa Skills Kit service or an edge user of this prefix, on functions of this prefix and region."
  }
}

run "deploy_role_may_only_read_the_official_adapter_layer_in_its_region" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && contains(flatten([s.Action]), "lambda:GetLayerVersion") && s.Resource == "arn:aws:lambda:eu-west-1:753240598075:layer:LambdaAdapterLayerArm64:*"
    ])
    error_message = "Only the arm64 Lambda Web Adapter layer of its publisher, in the one region, may be read."
  }
}

run "execution_boundary_has_no_action_outside_the_documented_maximum" {
  command = apply

  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement : flatten([s.Action]) if s.Effect == "Allow"
    ])) == toset(["ssm:GetParametersByPath", "kms:Decrypt"])
    error_message = "The execution boundary may allow only ssm:GetParametersByPath (the one call of the key source) and kms:Decrypt."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement :
      s.Effect == "Deny" && toset(flatten([s.Action])) == toset(["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]) && s.Resource == "*"
    ])
    error_message = "The execution boundary must deny log writes."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : r != "*" && strcontains(r, ":eu-west-1:123456789012:")]) if s.Effect == "Allow"
    ])
    error_message = "The execution boundary has no wildcard resource and no wildcard region in an Allow."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_policy.exec_boundary.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : strcontains(r, "/voice-bridge") || strcontains(r, ":key/")]) if s.Effect == "Allow"
    ])
    error_message = "The execution boundary reaches only the key path of this repository."
  }
}

run "edge_boundary_has_no_action_outside_the_two_invokes" {
  command = apply

  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_policy.edge_boundary.policy).Statement : flatten([s.Action])
    ])) == toset(["lambda:InvokeFunctionUrl", "lambda:InvokeFunction"])
    error_message = "The edge boundary may contain exactly the two invoke actions."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_policy.edge_boundary.policy).Statement :
      s.Resource == "arn:aws:lambda:eu-west-1:123456789012:function:voice-bridge-*" && (can(s.Condition.Bool["lambda:InvokedViaFunctionUrl"]) || s.Condition.StringEquals["lambda:FunctionUrlAuthType"] == "AWS_IAM")
    ])
    error_message = "Both invoke actions must keep their conditions and be limited to the prefix's functions in the one region."
  }
}

run "boundary_arns_are_the_ones_the_live_configuration_computes" {
  command = apply

  assert {
    condition     = aws_iam_policy.exec_boundary.name == "voice-bridge-boundary-exec" && aws_iam_policy.edge_boundary.name == "voice-bridge-boundary-edge"
    error_message = "The boundary names are a contract with infra/live: arn:aws:iam::<account>:policy/<prefix>-boundary-exec and -edge."
  }
}

run "state_bucket_is_private_versioned_and_encrypted" {
  command = apply

  assert {
    condition = (
      aws_s3_bucket_public_access_block.state.block_public_acls
      && aws_s3_bucket_public_access_block.state.block_public_policy
      && aws_s3_bucket_public_access_block.state.ignore_public_acls
      && aws_s3_bucket_public_access_block.state.restrict_public_buckets
    )
    error_message = "All four public access blocks must be on."
  }
  assert {
    condition     = aws_s3_bucket_versioning.state.versioning_configuration[0].status == "Enabled"
    error_message = "State versioning must be enabled."
  }
  assert {
    condition     = one(one(aws_s3_bucket_server_side_encryption_configuration.state.rule).apply_server_side_encryption_by_default).sse_algorithm == "AES256"
    error_message = "State must be encrypted with the S3-managed key."
  }
}

run "state_bucket_is_readable_only_by_deploy_role_and_named_principals_over_tls" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_s3_bucket_policy.state.policy).Statement :
      s.Effect == "Deny" && s.Condition.Bool["aws:SecureTransport"] == "false"
      if can(s.Condition.Bool)
    ])
    error_message = "Plain HTTP must be denied."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_s3_bucket_policy.state.policy).Statement :
      s.Effect == "Deny" && toset(s.Condition.StringNotEquals["aws:PrincipalArn"]) == toset([aws_iam_role.deploy.arn, aws_iam_role.plan.arn, "arn:aws:iam::123456789012:role/owner-admin"])
      if can(s.Condition.StringNotEquals)
    ])
    error_message = "Everyone except the deploy role, the plan role and the named principals must be denied."
  }
}

run "deploy_role_may_manage_only_prefixed_dashboards_and_alarm_topics" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Sid == "ManageOwnDashboards"
      && s.Resource == "arn:aws:cloudwatch::123456789012:dashboard/voice-bridge-*"
      && toset(s.Action) == toset(["cloudwatch:PutDashboard", "cloudwatch:GetDashboard", "cloudwatch:DeleteDashboards"])
    ])
    error_message = "Dashboards must be manageable only under the name prefix, with exactly put, get and delete."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Sid == "ManageOwnAlarmTopicsAndSubscriptions"
      && s.Resource == "arn:aws:sns:eu-west-1:123456789012:voice-bridge-*"
      && alltrue([for a in s.Action : startswith(a, "sns:")])
      && !contains(s.Action, "sns:Publish")
    ])
    error_message = "SNS must be manageable only for topics under the name prefix in the one region, and the deploy role must not publish."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      alltrue([for a in flatten([s.Action]) : !endswith(a, "*")])
      if s.Effect == "Allow"
    ])
    error_message = "No Allow statement may use a wildcard action."
  }
}

run "no_rotation_role_without_rotation_apps" {
  command = apply

  assert {
    condition     = length(aws_iam_role.rotate) == 0 && length(output.rotation_role_arns) == 0
    error_message = "Without rotation_apps there must be no rotation role."
  }
  assert {
    condition     = !anytrue([for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement : s.Sid == "DenyChangingTheRotationRoles"])
    error_message = "Without a rotation role the deploy policy must not carry the rotation deny."
  }
}

run "rotation_role_trust_is_pinned_to_repository_id_owner_id_audience_and_environment" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = (
      jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:example-owner@155678024/example-repo@1476774620:environment:rotation-example-app"
      && jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:aud"] == "sts.amazonaws.com"
    )
    error_message = "The rotation trust must pin the immutable subject (owner id, repository id, environment rotation-APP) and the audience."
  }
  assert {
    condition     = toset(keys(jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition)) == toset(["StringEquals"]) && toset(keys(jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition.StringEquals)) == toset(["token.actions.githubusercontent.com:sub", "token.actions.githubusercontent.com:aud", "token.actions.githubusercontent.com:job_workflow_ref"])
    error_message = "The rotation trust must hold exactly the subject, audience and workflow conditions, compared with StringEquals."
  }
  assert {
    condition     = jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:job_workflow_ref"] == "example-owner/example-repo/.github/workflows/rotate-keys.yml@refs/heads/main"
    error_message = "Only the rotation workflow file on main may assume a rotation role."
  }
  assert {
    condition = (
      length(jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement) == 1
      && jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Action == "sts:AssumeRoleWithWebIdentity"
      && jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Principal.Federated == data.aws_iam_openid_connect_provider.github.arn
    )
    error_message = "The rotation role must be assumable only through web identity from the GitHub provider, by one statement."
  }
  assert {
    condition     = alltrue([for k, v in jsondecode(aws_iam_role.rotate["example-app"].assume_role_policy).Statement[0].Condition.StringEquals : v != "" && !can(regex("\\*", v))])
    error_message = "Rotation trust conditions must be exact values, no wildcard and no empty value."
  }
  assert {
    condition     = aws_iam_role.rotate["example-app"].name == "voice-bridge-example-app-rotate"
    error_message = "The role name is PREFIX-APP-rotate."
  }
}

run "rotation_role_trust_differs_from_the_deploy_trust_and_per_app" {
  command = apply

  variables {
    rotation_apps = ["app-one", "app-two"]
  }

  assert {
    condition = (
      jsondecode(aws_iam_role.rotate["app-one"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] != jsondecode(aws_iam_role.rotate["app-two"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"]
      && jsondecode(aws_iam_role.rotate["app-one"].assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] != jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"]
    )
    error_message = "Each app has its own environment, and the deploy environment must not be able to assume a rotation role."
  }
  assert {
    condition     = length(aws_iam_role.rotate) == 2 && toset(keys(output.rotation_role_arns)) == toset(["app-one", "app-two"])
    error_message = "One rotation role and one output entry per app."
  }
}

run "rotation_role_cannot_read_key_values" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Deny" && s.Resource == "*"
      && toset(flatten([s.Action])) == toset(["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory", "kms:Decrypt"])
    ])
    error_message = "The rotation role must be explicitly denied every SSM read and kms:Decrypt, on every resource."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : contains(["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory", "kms:Decrypt"], a) || a == "*" || endswith(a, ":*")])
    ])
    error_message = "No Allow of the rotation role may read a key, decrypt, or use a wildcard action."
  }
  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement : flatten([s.Action]) if s.Effect == "Allow" && startswith(s.Sid, "StageAndRetire")
    ])) == toset(["ssm:PutParameter", "ssm:DeleteParameter"])
    error_message = "Key parameters may be written and deleted, nothing else."
  }
}

run "rotation_role_writes_only_the_link_and_token_keys_of_its_app" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Sid == "StageAndRetireRotatingKeys" && toset(s.Resource) == toset([
        "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example-app/link/*",
        "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example-app/token/*",
      ])
    ])
    error_message = "Writes must be limited to link and token of the one app, in the one region."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Deny" && s.Sid == "DenyOverwritingKeys" && s.Action == ["ssm:PutParameter"]
      && s.Condition.Bool["ssm:Overwrite"] == "true" && length(s.Resource) == 2
    ])
    error_message = "Overwriting an existing key parameter must be denied on the key paths."
  }
}

run "rotation_role_cannot_touch_the_client_secret_path" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Deny" && s.Action == ["ssm:*"] && toset(s.Resource) == toset([
        "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example-app/client-secret",
        "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/example-app/client-secret/*",
      ])
    ])
    error_message = "Every SSM action on the client secret of the app must be denied: it is entered in the Alexa console by the owner."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Allow" && anytrue([for r in flatten([s.Resource]) : can(regex("client-secret", r))])
    ])
    error_message = "No Allow may name the client secret path."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      alltrue([for r in flatten([s.Resource]) : can(regex("/(link|token)/\\*$", r))])
      if s.Effect == "Allow" && startswith(s.Action[0], "ssm:") && s.Sid != "ListKeyMetadata"
    ])
    error_message = "Apart from the metadata listing, every SSM Allow must stay on the two rotating key types."
  }
}

run "rotation_role_holds_no_iam_lambda_or_access_key_right" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Effect == "Allow" && anytrue([for a in flatten([s.Action]) : startswith(a, "iam:") || startswith(a, "lambda:")])
    ])
    error_message = "The rotation tool calls SSM and SNS only: no Allow may name an iam or lambda action (access keys, identities, policies, function URLs)."
  }
  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement : flatten([s.Action]) if s.Effect == "Allow"
    ])) == toset(["ssm:DescribeParameters", "ssm:PutParameter", "ssm:DeleteParameter", "sns:Publish"])
    error_message = "The rotation role may allow exactly the four calls the tool makes."
  }
}

run "rotation_role_other_permissions_are_the_adr_minimum" {
  command = apply

  variables {
    rotation_apps = ["example-app"]
  }

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Sid == "Alert" && s.Action == ["sns:Publish"] && s.Resource == "arn:aws:sns:eu-west-1:123456789012:voice-bridge-example-app-alarms"
    ])
    error_message = "Alerts may be published to the one alarm topic of the app only."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      alltrue([for r in flatten([s.Resource]) : r != "*"])
      if s.Effect == "Allow" && s.Sid != "ListKeyMetadata"
    ])
    error_message = "Only the metadata listing (no resource-level support) may use the wildcard resource in an Allow."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.rotate["example-app"].policy).Statement :
      s.Sid == "ListKeyMetadata" && s.Action == ["ssm:DescribeParameters"]
    ])
    error_message = "The wildcard may carry only ssm:DescribeParameters, which returns names and metadata, never values."
  }
}

run "deploy_role_cannot_modify_a_rotation_role" {
  command = apply

  variables {
    rotation_apps = ["app-one", "app-two"]
  }

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny"
      && toset(flatten([s.Resource])) == toset(["arn:aws:iam::123456789012:role/voice-bridge-app-one-rotate", "arn:aws:iam::123456789012:role/voice-bridge-app-two-rotate"])
      && alltrue([for a in ["iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole", "iam:DeleteRole", "iam:TagRole", "iam:AttachRolePolicy", "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "The deploy role must be explicitly denied every IAM mutation of each rotation role."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && contains(flatten([s.Action]), "iam:CreateAccessKey")
    ])
    error_message = "The deploy role must still be denied iam:CreateAccessKey."
  }
}

run "rotation_apps_are_validated" {
  command = plan

  variables {
    rotation_apps = ["Bad App"]
  }

  expect_failures = [var.rotation_apps]
}

run "a_manual_key_type_cannot_also_rotate" {
  command = plan

  variables {
    manual_key_types = ["link"]
  }

  expect_failures = [var.manual_key_types]
}

run "the_name_prefix_is_validated" {
  command = plan

  variables {
    name_prefix = "Bad Prefix"
  }

  expect_failures = [var.name_prefix]
}

run "plan_role_trust_is_pinned_to_the_plan_environment_and_differs_from_the_deploy_trust" {
  command = apply

  assert {
    condition = (
      jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:example-owner@155678024/example-repo@1476774620:environment:plan"
      && jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:aud"] == "sts.amazonaws.com"
    )
    error_message = "The plan trust must pin the immutable subject (owner id, repository id, environment plan) and the audience."
  }
  assert {
    condition     = toset(keys(jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition)) == toset(["StringEquals"]) && toset(keys(jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals)) == toset(["token.actions.githubusercontent.com:sub", "token.actions.githubusercontent.com:aud"])
    error_message = "The plan trust must hold exactly the subject and audience conditions, compared with StringEquals. In particular there is no pull_request or branch subject: nothing plans on a pull request."
  }
  assert {
    condition = (
      length(jsondecode(aws_iam_role.plan.assume_role_policy).Statement) == 1
      && jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Action == "sts:AssumeRoleWithWebIdentity"
      && jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Principal.Federated == data.aws_iam_openid_connect_provider.github.arn
    )
    error_message = "The plan role must be assumable only through web identity from the GitHub provider, by one statement."
  }
  assert {
    condition     = alltrue([for k, v in jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals : v != "" && !can(regex("\\*", v))])
    error_message = "Plan trust conditions must be exact values, no wildcard and no empty value."
  }
  assert {
    condition     = jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] != jsondecode(aws_iam_role.deploy.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"]
    error_message = "The plan job and the apply job must be told apart by their environment: the plan trust must differ from the deploy trust."
  }
  assert {
    condition     = aws_iam_role.plan.name == "voice-bridge-plan" && output.plan_role_arn == "arn:aws:iam::123456789012:role/voice-bridge-plan"
    error_message = "The plan role is PREFIX-plan and its ARN is an output."
  }
  assert {
    condition     = aws_iam_role.plan.permissions_boundary == null
    error_message = "The plan role carries no boundary: it has no write to bound, and the execution boundary would only mislead."
  }
}

run "plan_role_environment_can_be_renamed" {
  command = apply

  variables {
    github_plan_environment = "plan-ci"
  }

  assert {
    condition     = jsondecode(aws_iam_role.plan.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:example-owner@155678024/example-repo@1476774620:environment:plan-ci"
    error_message = "The plan environment name comes from the variable."
  }
}

run "plan_environment_must_differ_from_the_deploy_environment" {
  command = plan

  variables {
    github_plan_environment = "production"
  }

  expect_failures = [var.github_plan_environment]
}

run "plan_environment_must_be_a_plain_name" {
  command = plan

  variables {
    github_plan_environment = "plan:*"
  }

  expect_failures = [var.github_plan_environment]
}

run "plan_role_has_no_write_action_only_gets_lists_and_describes" {
  command = apply

  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      alltrue([for a in flatten([s.Action]) : can(regex("^(s3|lambda|iam|cloudwatch|sns):(Get|List|Describe)[A-Za-z]*$", a))])
      if s.Effect == "Allow"
    ])
    error_message = "Every Allow of the plan role must be a Get, List or Describe call of s3, lambda, iam, cloudwatch or sns. No write, no ssm, no kms, no sts."
  }
  assert {
    condition = toset(flatten([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement : flatten([s.Action]) if s.Effect == "Allow"
    ])) == toset(["s3:ListBucket", "s3:GetObject", "lambda:GetFunction", "lambda:GetFunctionConfiguration", "lambda:GetFunctionCodeSigningConfig", "lambda:GetFunctionConcurrency", "lambda:GetFunctionUrlConfig", "lambda:GetFunctionRecursionConfig", "lambda:GetRuntimeManagementConfig", "lambda:ListVersionsByFunction", "lambda:GetPolicy", "lambda:ListTags", "iam:GetRole", "iam:GetRolePolicy", "iam:ListRolePolicies", "iam:ListAttachedRolePolicies", "iam:ListInstanceProfilesForRole", "iam:ListRoleTags", "iam:GetUser", "iam:GetUserPolicy", "iam:ListUserPolicies", "iam:ListAttachedUserPolicies", "iam:ListGroupsForUser", "iam:ListUserTags", "cloudwatch:ListTagsForResource", "cloudwatch:DescribeAlarms", "cloudwatch:GetDashboard", "sns:GetTopicAttributes", "sns:ListTagsForResource", "sns:GetSubscriptionAttributes", "sns:ListSubscriptionsByTopic"])
    error_message = "The plan role's Allow set is pinned. Adding an action is a deliberate change of this test, in the same pull request."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      anytrue([for a in flatten([s.Action]) : can(regex("^[a-z0-9]+:(Put|Create|Delete|Update|Tag|Untag|Attach|Detach|Add|Remove|Set|Pass|Assume|Invoke|Publish|Subscribe|Unsubscribe|Decrypt|Encrypt)", a))])
      if s.Effect == "Allow"
    ])
    error_message = "No Allow of the plan role may name a verb that changes, passes, assumes, invokes or decrypts anything."
  }
}

run "plan_role_cannot_pass_roles_read_keys_assume_roles_or_write_state" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Deny" && s.Action == ["iam:PassRole"] && s.Resource == "*"
    ])
    error_message = "The plan role must be denied iam:PassRole on every resource."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Deny"
      && toset(flatten([s.Action])) == toset(["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"])
      && toset(flatten([s.Resource])) == toset(["arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge", "arn:aws:ssm:eu-west-1:123456789012:parameter/voice-bridge/*"])
    ])
    error_message = "The plan role must be explicitly denied ssm:GetParameter* on the key path prefix and below."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Deny" && flatten([s.Action]) == ["kms:Decrypt"] && try(s.Condition.StringLike["kms:ViaService"] == "ssm.*.amazonaws.com", false)
    ])
    error_message = "The plan role must be explicitly denied kms:Decrypt through SSM."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Deny" && s.Action == ["sts:AssumeRole"] && s.Resource == "arn:aws:iam::123456789012:role/voice-bridge-*"
    ])
    error_message = "The plan role must be denied sts:AssumeRole on every role of the prefix."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Deny" && s.Resource == "arn:aws:s3:::example-state-bucket/*"
      && alltrue([for a in ["s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "The plan role must be explicitly denied every write to the state bucket, the .tflock object included (the plan runs with -lock=false)."
  }
}

run "plan_role_reads_the_live_state_only_and_stays_on_the_prefix" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Allow" && s.Action == ["s3:GetObject"] && s.Resource == "arn:aws:s3:::example-state-bucket/live/*"
    ])
    error_message = "State may be read under live/ only, never the bootstrap state."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      s.Effect == "Allow" && s.Action == ["s3:ListBucket"] && s.Resource == "arn:aws:s3:::example-state-bucket"
    ])
    error_message = "Listing is allowed on the state bucket itself."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      alltrue([for r in flatten([s.Resource]) : r != "*"])
      if s.Effect == "Allow" && s.Sid != "DescribeAlarms"
    ])
    error_message = "Only DescribeAlarms (no resource-level support) may use the wildcard resource in an Allow."
  }
  assert {
    condition = alltrue([
      for s in jsondecode(aws_iam_role_policy.plan.policy).Statement :
      alltrue([
        for r in flatten([s.Resource]) :
        can(regex("^arn:aws:(lambda|sns|cloudwatch):eu-west-1:123456789012:", r))
        || startswith(r, "arn:aws:cloudwatch::123456789012:dashboard/voice-bridge-")
        || startswith(r, "arn:aws:iam::123456789012:role/voice-bridge-")
        || startswith(r, "arn:aws:iam::123456789012:user/voice-bridge-")
        || startswith(r, "arn:aws:s3:::example-state-bucket")
      ])
      if s.Effect == "Allow" && s.Sid != "DescribeAlarms"
    ])
    error_message = "Every Allow resource of the plan role belongs to this repository: its prefix in the one region and account, or its state bucket."
  }
}

run "deploy_role_cannot_modify_the_plan_role" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Deny" && s.Resource == aws_iam_role.plan.arn
      && alltrue([for a in ["iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole", "iam:DeleteRole", "iam:TagRole", "iam:AttachRolePolicy", "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary"] : contains(flatten([s.Action]), a)])
    ])
    error_message = "The deploy role must be explicitly denied every IAM mutation of the plan role: the guard that proves a plan harmless must not be editable by the role that applies."
  }
}

run "deploy_role_state_access_stays_below_live_and_never_reaches_the_bootstrap_state" {
  command = apply

  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && s.Sid == "StateObjects" && s.Resource == "arn:aws:s3:::example-state-bucket/live/*"
      && toset(s.Action) == toset(["s3:GetObject", "s3:PutObject", "s3:DeleteObject"])
    ])
    error_message = "The deploy role may read, write and delete state objects under live/ only (the lock object included), never the bootstrap state."
  }
  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && anytrue([for r in flatten([s.Resource]) : r == "arn:aws:s3:::example-state-bucket/*"])
    ])
    error_message = "No Allow of the deploy role may cover the whole state bucket."
  }
}

run "deploy_role_cannot_change_a_trust_policy_and_passes_roles_to_lambda_only" {
  command = apply

  assert {
    condition = !anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && contains(flatten([s.Action]), "iam:UpdateAssumeRolePolicy")
    ])
    error_message = "iam:UpdateAssumeRolePolicy carries no boundary condition key, so it cannot be granted safely: no Allow may name it."
  }
  assert {
    condition = anytrue([
      for s in jsondecode(aws_iam_role_policy.deploy.policy).Statement :
      s.Effect == "Allow" && s.Action == ["iam:PassRole"] && s.Resource == "arn:aws:iam::123456789012:role/voice-bridge-*"
      && s.Condition.StringEquals["iam:PassedToService"] == "lambda.amazonaws.com"
    ])
    error_message = "iam:PassRole must be limited to roles of the prefix and to the Lambda service."
  }
}
