# Once per repository in an AWS account that already runs other projects: the
# deploy role and the read-only plan role of this repository, its permissions boundaries, optional key
# rotation roles and its OpenTofu state bucket. Applied by the owner through
# infra/bootstrap before remote state exists; see docs/ops/aws-setup.md.
#
# What it does NOT create, on purpose (ADR 0001, decision Q7):
#  - the GitHub OIDC provider. An account has one per URL and another
#    repository's baseline owns it; this module only reads it.
#  - a budget. The account budget of the sibling project covers this one.

locals {
  oidc_host = "token.actions.githubusercontent.com"

  # GitHub's immutable subject prefix: owner and repository with their numeric ids.
  repo_subject_prefix = "repo:${var.github_owner}@${var.github_owner_id}/${var.github_repository}@${var.github_repository_id}"

  # The one subject that may assume the deploy role.
  deploy_subject = "${local.repo_subject_prefix}:environment:${var.github_environment}"

  # The one subject that may assume the read-only plan role: a job in the plan environment, which has no
  # required reviewer and, like the deploy environment, deploys from main only.
  plan_subject = "${local.repo_subject_prefix}:environment:${var.github_plan_environment}"

  # The workflow file that runs the rotation tool, as the OIDC claim job_workflow_ref names it.
  rotation_workflow_ref = "${var.github_owner}/${var.github_repository}/.github/workflows/rotate-keys.yml@refs/heads/main"

  # The plan role reads the state of the live configurations only (key live/<app>/terraform.tfstate, as the
  # Deploy infra workflow initialises it), never the optional bootstrap state under bootstrap/.
  plan_state_objects_arn = "${aws_s3_bucket.state.arn}/live/*"

  # Official Lambda Web Adapter layer account. The deploy role may only read
  # layer versions of this publisher, in this region.
  web_adapter_layer_arn = "arn:aws:lambda:${var.region}:753240598075:layer:LambdaAdapterLayerArm64:*"

  exec_boundary_arn = "arn:aws:iam::${var.account_id}:policy/${var.name_prefix}-boundary-exec"
  edge_boundary_arn = "arn:aws:iam::${var.account_id}:policy/${var.name_prefix}-boundary-edge"

  key_path = coalesce(var.key_path_prefix, "/${var.name_prefix}")

  key_path_arns = [
    "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}",
    "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}/*",
  ]

  function_arns = "arn:aws:lambda:${var.region}:${var.account_id}:function:${var.name_prefix}-*"
}

# Read, never create: the account's GitHub OIDC provider (one per URL and account).
data "aws_iam_openid_connect_provider" "github" {
  url = "https://${local.oidc_host}"
}

# Trust is pinned to the exact subject of a deploy job and to the audience. AWS
# refuses a GitHub OIDC trust without a condition on `sub`. The subject is built
# in GitHub's immutable form, `repo:OWNER@OWNER_ID/REPO@REPO_ID:environment:NAME`,
# so it carries the numeric owner and repository ids (a renamed or re-created
# repository cannot match, and neither can any other repository of the same
# account) and the protected environment (a pull request from a fork, or a job
# outside that environment, cannot match). The repository must have immutable
# subject claims switched on; see docs/ops/aws-setup.md.
resource "aws_iam_role" "deploy" {
  name                 = "${var.name_prefix}-deploy"
  description          = "Assumed by GitHub Actions through OIDC to plan and apply the infrastructure of one repository."
  max_session_duration = 3600
  tags                 = var.tags

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubActionsOidcPinnedToOneSubject"
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = data.aws_iam_openid_connect_provider.github.arn }
      Condition = {
        StringEquals = {
          "${local.oidc_host}:aud" = "sts.amazonaws.com"
          "${local.oidc_host}:sub" = local.deploy_subject
        }
      }
    }]
  })
}

# The read-only plan role: what `tofu plan` assumes, so that a plan job (which a reviewer approves nothing for)
# can never change anything in the account. Only an apply, after the reviewer has read the plan, uses the deploy
# role. Trust is pinned like the deploy role's, to a different environment (the plan environment), so a job in
# the production environment cannot use it and a job in the plan environment cannot use the deploy role.
resource "aws_iam_role" "plan" {
  name                 = "${var.name_prefix}-plan"
  description          = "Assumed by GitHub Actions through OIDC to run tofu plan. Read-only: it cannot change anything and cannot read keys."
  max_session_duration = 3600
  tags                 = var.tags

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubActionsOidcPinnedToTheOnePlanSubject"
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = data.aws_iam_openid_connect_provider.github.arn }
      Condition = {
        StringEquals = {
          "${local.oidc_host}:aud" = "sts.amazonaws.com"
          "${local.oidc_host}:sub" = local.plan_subject
        }
      }
    }]
  })
}

# Every Allow is a Get, List or Describe call: the refresh reads that `tofu plan` makes for the resources the
# modules declare, on this prefix, in this region. Nothing writes, nothing passes a role, nothing reads a key.
# The state is read, never written: the plan runs with -lock=false, because the native S3 lock is a PutObject
# and DeleteObject of the .tflock object and this role may write no object at all. That is safe here because a
# plan writes no state, the workflow runs one deploy per app at a time, and the apply refuses a saved plan whose
# state changed since it was computed.
resource "aws_iam_role_policy" "plan" {
  name = "read-${var.name_prefix}-resources"
  role = aws_iam_role.plan.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "StateBucketList"
        Effect   = "Allow"
        Action   = ["s3:ListBucket"]
        Resource = aws_s3_bucket.state.arn
      },
      {
        Sid      = "ReadLiveStateOnly"
        Effect   = "Allow"
        Action   = ["s3:GetObject"]
        Resource = local.plan_state_objects_arn
      },
      {
        Sid    = "ReadOwnFunctions"
        Effect = "Allow"
        Action = [
          "lambda:GetFunction", "lambda:GetFunctionConfiguration", "lambda:GetFunctionCodeSigningConfig",
          "lambda:GetFunctionConcurrency", "lambda:GetFunctionUrlConfig", "lambda:GetFunctionRecursionConfig",
          "lambda:GetRuntimeManagementConfig", "lambda:ListVersionsByFunction", "lambda:GetPolicy", "lambda:ListTags",
        ]
        Resource = local.function_arns
      },
      {
        Sid    = "ReadOwnRolesAndUsers"
        Effect = "Allow"
        Action = [
          "iam:GetRole", "iam:GetRolePolicy", "iam:ListRolePolicies", "iam:ListAttachedRolePolicies",
          "iam:ListInstanceProfilesForRole", "iam:ListRoleTags",
          "iam:GetUser", "iam:GetUserPolicy", "iam:ListUserPolicies", "iam:ListAttachedUserPolicies",
          "iam:ListGroupsForUser", "iam:ListUserTags",
        ]
        Resource = [
          "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*",
          "arn:aws:iam::${var.account_id}:user/${var.name_prefix}-*",
        ]
      },
      {
        Sid      = "ReadOwnAlarms"
        Effect   = "Allow"
        Action   = ["cloudwatch:ListTagsForResource"]
        Resource = "arn:aws:cloudwatch:${var.region}:${var.account_id}:alarm:${var.name_prefix}-*"
      },
      {
        # DescribeAlarms has no resource-level permissions.
        Sid      = "DescribeAlarms"
        Effect   = "Allow"
        Action   = ["cloudwatch:DescribeAlarms"]
        Resource = "*"
      },
      {
        Sid      = "ReadOwnDashboards"
        Effect   = "Allow"
        Action   = ["cloudwatch:GetDashboard"]
        Resource = "arn:aws:cloudwatch::${var.account_id}:dashboard/${var.name_prefix}-*"
      },
      {
        Sid    = "ReadOwnAlarmTopicsAndSubscriptions"
        Effect = "Allow"
        Action = [
          "sns:GetTopicAttributes", "sns:ListTagsForResource",
          "sns:GetSubscriptionAttributes", "sns:ListSubscriptionsByTopic",
        ]
        Resource = "arn:aws:sns:${var.region}:${var.account_id}:${var.name_prefix}-*"
      },
      {
        # Belt and braces: the Allows above name no write, but an explicit Deny survives any later edit that
        # adds one by mistake.
        Sid      = "DenyStateWrites"
        Effect   = "Deny"
        Action   = ["s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion"]
        Resource = "${aws_s3_bucket.state.arn}/*"
      },
      {
        Sid      = "DenyPassingAnyRole"
        Effect   = "Deny"
        Action   = ["iam:PassRole"]
        Resource = "*"
      },
      {
        Sid      = "DenyReadingKeyParameters"
        Effect   = "Deny"
        Action   = ["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"]
        Resource = local.key_path_arns
      },
      {
        Sid      = "DenyDecryptViaSsm"
        Effect   = "Deny"
        Action   = ["kms:Decrypt"]
        Resource = "*"
        Condition = {
          StringLike = { "kms:ViaService" = "ssm.*.amazonaws.com" }
        }
      },
      {
        # The roles of the prefix (execution roles, the deploy role, rotation roles) can read keys or write.
        Sid      = "DenyAssumingTheRolesOfThePrefix"
        Effect   = "Deny"
        Action   = ["sts:AssumeRole"]
        Resource = "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*"
      },
    ]
  })
}

# Permissions boundaries (customer-managed policies cost nothing). They cap what
# any role or user the deploy role creates can ever do, whatever inline policy
# it writes: the deploy role may only create roles and users that carry them.
# Their ARNs are computed from the account id and prefix so the live
# configurations can refer to them without a data source.
resource "aws_iam_policy" "exec_boundary" {
  name        = "${var.name_prefix}-boundary-exec"
  description = "Maximum permissions of a function execution role: read key parameters and decrypt them through SSM. Never logs."
  tags        = var.tags

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "ReadKeyParameters"
        Effect   = "Allow"
        Action   = ["ssm:GetParametersByPath"] # the one call the key source makes
        Resource = local.key_path_arns
      },
      {
        Sid      = "DecryptViaSsmForKeyParametersOnly"
        Effect   = "Allow"
        Action   = ["kms:Decrypt"]
        Resource = "arn:aws:kms:${var.region}:${var.account_id}:key/*"
        Condition = {
          StringEquals = { "kms:ViaService" = "ssm.${var.region}.amazonaws.com" }
          StringLike   = { "kms:EncryptionContext:PARAMETER_ARN" = "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}/*" }
        }
      },
      {
        Sid      = "DenyLogWrites"
        Effect   = "Deny"
        Action   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
        Resource = "*"
      },
      {
        # Lambda puts lambda:SourceFunctionArn into the credentials of every call that the function code
        # makes from inside its execution environment. Credentials used anywhere else (a role that someone
        # assumes out of band) do not carry it. So a role with this boundary can read keys only as a running
        # function, never as a person or a leaked role session that was assumed directly. The decrypt through
        # SSM happens inside these GetParameter* calls, so no separate kms:Decrypt deny is added: it would
        # protect nothing more, and it is not documented that the call SSM makes to KMS carries the source
        # function ARN, so it could break the functions' own reads.
        Sid      = "DenyReadingKeysOutsideAFunction"
        Effect   = "Deny"
        Action   = ["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"]
        Resource = "*"
        Condition = {
          Null = { "lambda:SourceFunctionArn" = "true" }
        }
      },
    ]
  })
}

resource "aws_iam_policy" "edge_boundary" {
  name        = "${var.name_prefix}-boundary-edge"
  description = "Maximum permissions of an edge user: invoke function URLs, nothing else."
  tags        = var.tags

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "InvokeFunctionUrl"
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunctionUrl"]
        Resource = local.function_arns
        Condition = {
          StringEquals = { "lambda:FunctionUrlAuthType" = "AWS_IAM" }
        }
      },
      {
        Sid      = "InvokeFunctionOnlyViaItsUrl"
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunction"]
        Resource = local.function_arns
        Condition = {
          Bool = { "lambda:InvokedViaFunctionUrl" = "true" }
        }
      },
    ]
  })
}

resource "aws_iam_role_policy" "deploy" {
  name = "manage-${var.name_prefix}-resources"
  role = aws_iam_role.deploy.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat([
      {
        Sid      = "StateBucketList"
        Effect   = "Allow"
        Action   = ["s3:ListBucket"]
        Resource = aws_s3_bucket.state.arn
      },
      {
        Sid    = "StateObjects"
        Effect = "Allow"
        Action = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"]
        # live/ only: the bootstrap state (bootstrap/...) and anything else in the bucket stay out of reach.
        # The native lock object (live/APP/terraform.tfstate.tflock) is below the same prefix.
        Resource = "${aws_s3_bucket.state.arn}/live/*"
      },
      {
        Sid    = "ManageOwnFunctions"
        Effect = "Allow"
        Action = [
          "lambda:CreateFunction", "lambda:DeleteFunction", "lambda:GetFunction",
          "lambda:GetFunctionConfiguration", "lambda:GetFunctionCodeSigningConfig",
          "lambda:UpdateFunctionCode", "lambda:UpdateFunctionConfiguration",
          "lambda:ListVersionsByFunction",
          "lambda:PutFunctionConcurrency", "lambda:DeleteFunctionConcurrency", "lambda:GetFunctionConcurrency",
          "lambda:CreateFunctionUrlConfig", "lambda:UpdateFunctionUrlConfig",
          "lambda:DeleteFunctionUrlConfig", "lambda:GetFunctionUrlConfig",
          "lambda:RemovePermission", "lambda:GetPolicy",
          "lambda:TagResource", "lambda:UntagResource", "lambda:ListTags",
        ]
        Resource = local.function_arns
      },
      {
        # A resource policy statement may name only the Alexa Skills Kit service or an edge user of this
        # prefix as its principal (condition key lambda:Principal, valid for lambda:AddPermission). Whether the
        # service principal is matched as written is verified by the first apply (docs/ops/aws-setup.md).
        Sid      = "AddPermissionsForAlexaAndEdgeUsersOnly"
        Effect   = "Allow"
        Action   = ["lambda:AddPermission"]
        Resource = local.function_arns
        Condition = {
          StringLike = {
            "lambda:Principal" = [
              "alexa-appkit.amazon.com",
              "arn:aws:iam::${var.account_id}:user/${var.name_prefix}-*",
            ]
          }
        }
      },
      {
        Sid      = "UseOfficialWebAdapterLayer"
        Effect   = "Allow"
        Action   = ["lambda:GetLayerVersion"]
        Resource = local.web_adapter_layer_arn
      },
      {
        # Read, tag and delete. Changing what a role or user may DO needs the
        # boundary (next statements). The deploy role itself is denied below.
        Sid    = "InspectAndRemoveOwnRolesAndUsers"
        Effect = "Allow"
        Action = [
          "iam:GetRole", "iam:UpdateRole", "iam:DeleteRole", "iam:TagRole", "iam:UntagRole", "iam:ListRoleTags",
          "iam:GetRolePolicy", "iam:ListRolePolicies", "iam:ListAttachedRolePolicies", "iam:ListInstanceProfilesForRole",
          "iam:GetUser", "iam:UpdateUser", "iam:DeleteUser", "iam:TagUser", "iam:UntagUser", "iam:ListUserTags",
          "iam:GetUserPolicy", "iam:ListUserPolicies", "iam:ListAttachedUserPolicies", "iam:ListGroupsForUser",
        ]
        Resource = [
          "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*",
          "arn:aws:iam::${var.account_id}:user/${var.name_prefix}-*",
        ]
      },
      {
        # iam:UpdateAssumeRolePolicy is not listed on purpose: that action does not carry the
        # iam:PermissionsBoundary key, so an Allow with this condition never matched it. Granting it without the
        # condition would let this role re-point the trust of an execution role, which can read keys.
        Sid      = "CreateOrChangeRolesOnlyWithTheExecutionBoundary"
        Effect   = "Allow"
        Action   = ["iam:CreateRole", "iam:PutRolePolicy", "iam:DeleteRolePolicy"]
        Resource = "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*"
        Condition = {
          StringEquals = { "iam:PermissionsBoundary" = local.exec_boundary_arn }
        }
      },
      {
        Sid      = "CreateOrChangeUsersOnlyWithTheEdgeBoundary"
        Effect   = "Allow"
        Action   = ["iam:CreateUser", "iam:PutUserPolicy", "iam:DeleteUserPolicy"]
        Resource = "arn:aws:iam::${var.account_id}:user/${var.name_prefix}-*"
        Condition = {
          StringEquals = { "iam:PermissionsBoundary" = local.edge_boundary_arn }
        }
      },
      {
        Sid      = "PassOwnRolesToLambdaOnly"
        Effect   = "Allow"
        Action   = ["iam:PassRole"]
        Resource = "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*"
        Condition = {
          StringEquals = { "iam:PassedToService" = "lambda.amazonaws.com" }
        }
      },
      {
        Sid    = "ManageOwnAlarms"
        Effect = "Allow"
        Action = [
          "cloudwatch:PutMetricAlarm", "cloudwatch:DeleteAlarms",
          "cloudwatch:TagResource", "cloudwatch:UntagResource", "cloudwatch:ListTagsForResource",
        ]
        Resource = "arn:aws:cloudwatch:${var.region}:${var.account_id}:alarm:${var.name_prefix}-*"
      },
      {
        Sid      = "DescribeAlarms"
        Effect   = "Allow"
        Action   = ["cloudwatch:DescribeAlarms"]
        Resource = "*"
      },
      {
        # Dashboards support resource-level permissions; the ARN has no region part. aws_cloudwatch_dashboard
        # reads with GetDashboard, so ListDashboards (no resource-level support) is not needed.
        Sid      = "ManageOwnDashboards"
        Effect   = "Allow"
        Action   = ["cloudwatch:PutDashboard", "cloudwatch:GetDashboard", "cloudwatch:DeleteDashboards"]
        Resource = "arn:aws:cloudwatch::${var.account_id}:dashboard/${var.name_prefix}-*"
      },
      {
        # Alarm notification topics and their e-mail subscription, named by the prefix. Topics and
        # subscriptions are addressed by the topic ARN, so the prefix scope covers both.
        Sid    = "ManageOwnAlarmTopicsAndSubscriptions"
        Effect = "Allow"
        Action = [
          "sns:CreateTopic", "sns:DeleteTopic", "sns:GetTopicAttributes", "sns:SetTopicAttributes",
          "sns:TagResource", "sns:UntagResource", "sns:ListTagsForResource",
          "sns:Subscribe", "sns:Unsubscribe", "sns:GetSubscriptionAttributes", "sns:SetSubscriptionAttributes",
          "sns:ListSubscriptionsByTopic",
        ]
        Resource = "arn:aws:sns:${var.region}:${var.account_id}:${var.name_prefix}-*"
      },
      {
        # Keys are placed by the owner and are never visible to the pipeline.
        Sid      = "DenyReadingKeyParameters"
        Effect   = "Deny"
        Action   = ["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory"]
        Resource = local.key_path_arns
      },
      {
        Sid      = "DenyDecryptViaSsm"
        Effect   = "Deny"
        Action   = ["kms:Decrypt"]
        Resource = "*"
        Condition = {
          StringLike = { "kms:ViaService" = "ssm.*.amazonaws.com" }
        }
      },
      {
        # The Worker's access key is created and rotated outside the state.
        Sid      = "DenyCreatingAccessKeys"
        Effect   = "Deny"
        Action   = ["iam:CreateAccessKey", "iam:UpdateAccessKey"]
        Resource = "*"
      },
      {
        # The role that proves a plan is harmless must not be editable, or deletable, by the role that applies.
        Sid    = "DenyChangingThePlanRole"
        Effect = "Deny"
        Action = [
          "iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole",
          "iam:DeleteRole", "iam:TagRole", "iam:UntagRole", "iam:AttachRolePolicy", "iam:DetachRolePolicy",
          "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary",
        ]
        Resource = aws_iam_role.plan.arn
      },
      {
        # The pipeline must not be able to rewrite its own guards.
        Sid    = "DenyChangingTheDeployRoleItself"
        Effect = "Deny"
        Action = [
          "iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole",
          "iam:DeleteRole", "iam:TagRole", "iam:UntagRole", "iam:AttachRolePolicy", "iam:DetachRolePolicy",
          "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary",
        ]
        Resource = aws_iam_role.deploy.arn
      },
      {
        # The provider belongs to the account (and to the sibling project's baseline); this role never touches it.
        Sid    = "DenyChangingTheGitHubOidcProvider"
        Effect = "Deny"
        Action = [
          "iam:DeleteOpenIDConnectProvider", "iam:UpdateOpenIDConnectProviderThumbprint",
          "iam:AddClientIDToOpenIDConnectProvider", "iam:RemoveClientIDFromOpenIDConnectProvider",
          "iam:TagOpenIDConnectProvider", "iam:UntagOpenIDConnectProvider",
        ]
        Resource = data.aws_iam_openid_connect_provider.github.arn
      },
      {
        Sid    = "DenyChangingTheBoundaryPolicies"
        Effect = "Deny"
        Action = [
          "iam:CreatePolicyVersion", "iam:DeletePolicy", "iam:DeletePolicyVersion",
          "iam:SetDefaultPolicyVersion", "iam:TagPolicy", "iam:UntagPolicy",
        ]
        Resource = [local.exec_boundary_arn, local.edge_boundary_arn]
      },
      {
        Sid      = "DenyRemovingAnyBoundary"
        Effect   = "Deny"
        Action   = ["iam:DeleteRolePermissionsBoundary", "iam:DeleteUserPermissionsBoundary"]
        Resource = "*"
      },
      {
        Sid      = "DenySwappingARoleBoundary"
        Effect   = "Deny"
        Action   = ["iam:PutRolePermissionsBoundary"]
        Resource = "*"
        Condition = {
          StringNotEquals = { "iam:PermissionsBoundary" = local.exec_boundary_arn }
        }
      },
      {
        Sid      = "DenySwappingAUserBoundary"
        Effect   = "Deny"
        Action   = ["iam:PutUserPermissionsBoundary"]
        Resource = "*"
        Condition = {
          StringNotEquals = { "iam:PermissionsBoundary" = local.edge_boundary_arn }
        }
      },
      {
        # The modules use inline policies only; a managed policy would be a way
        # around the boundary conditions above.
        Sid      = "DenyAttachingManagedPolicies"
        Effect   = "Deny"
        Action   = ["iam:AttachRolePolicy", "iam:AttachUserPolicy", "iam:AttachGroupPolicy"]
        Resource = "*"
      },
      {
        # Null false: the key must be present. An update that does not change the auth type carries no key
        # and is not refused; every request that names an auth type must name AWS_IAM.
        Sid      = "DenyFunctionUrlsWithoutIamAuth"
        Effect   = "Deny"
        Action   = ["lambda:CreateFunctionUrlConfig", "lambda:UpdateFunctionUrlConfig"]
        Resource = "*"
        Condition = {
          StringNotEquals = { "lambda:FunctionUrlAuthType" = "AWS_IAM" }
          Null            = { "lambda:FunctionUrlAuthType" = "false" }
        }
      },
      {
        # The roles this deploy role creates can read keys when they are the execution role of a function.
        # The deploy role must not be able to assume one and read keys itself.
        Sid      = "DenyAssumingTheRolesItManages"
        Effect   = "Deny"
        Action   = ["sts:AssumeRole"]
        Resource = "arn:aws:iam::${var.account_id}:role/${var.name_prefix}-*"
      },
    ], local.deny_changing_rotation_roles)
  })
}

# Rotation roles: one per app, created here because the deploy role cannot create a role that may touch access
# keys. Each one stages and retires the rotating keys (link and token) of exactly one app and can never read a key
# value. It holds no IAM, Lambda or access key right: the tool calls only SSM and SNS. The client secret stays manual
# (ADR 0001, section 4).
locals {
  rotation_role_names = { for app in var.rotation_apps : app => "${var.name_prefix}-${app}-rotate" }
  rotation_role_arns  = { for app, name in local.rotation_role_names : app => "arn:aws:iam::${var.account_id}:role/${name}" }

  # The deploy role matches role/PREFIX-* and could otherwise rewrite a rotation role's trust or policy.
  deny_changing_rotation_roles = length(var.rotation_apps) == 0 ? [] : [{
    Sid    = "DenyChangingTheRotationRoles"
    Effect = "Deny"
    Action = [
      "iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole",
      "iam:DeleteRole", "iam:TagRole", "iam:UntagRole", "iam:AttachRolePolicy", "iam:DetachRolePolicy",
      "iam:PutRolePermissionsBoundary", "iam:DeleteRolePermissionsBoundary",
    ]
    Resource = values(local.rotation_role_arns)
  }]

  # Key parameters of one app that the rotation role may write: the only SSM names it may touch.
  rotation_key_arns = { for app in var.rotation_apps : app => [
    for type in var.rotation_key_types :
    "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}/${app}/${type}/*"
  ] }

  # Key types that stay manual: every SSM action on them is denied to the rotation role.
  rotation_manual_arns = { for app in var.rotation_apps : app => flatten([
    for type in var.manual_key_types : [
      "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}/${app}/${type}",
      "arn:aws:ssm:${var.region}:${var.account_id}:parameter${local.key_path}/${app}/${type}/*",
    ]
  ]) }
}

# Same trust pattern as the deploy role, with the environment rotation-APP. Deployments to that
# environment are limited to main by its deployment branch policy (docs/ops/aws-setup.md).
resource "aws_iam_role" "rotate" {
  for_each = local.rotation_role_names

  name                 = each.value
  description          = "Assumed by GitHub Actions through OIDC to rotate the rotating keys of one app. Writes keys, never reads them. Cannot create or delete access keys."
  max_session_duration = 3600
  tags                 = var.tags

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubActionsOidcPinnedToOneRotationEnvironment"
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = data.aws_iam_openid_connect_provider.github.arn }
      Condition = {
        StringEquals = {
          "${local.oidc_host}:aud" = "sts.amazonaws.com"
          "${local.oidc_host}:sub" = "${local.repo_subject_prefix}:environment:rotation-${each.key}"
          # Only the rotation workflow on main may assume the role, not another workflow that names the same
          # environment. The tool is built from the checked-out commit, so this limits what can run with the role.
          "${local.oidc_host}:job_workflow_ref" = local.rotation_workflow_ref
        }
      }
    }]
  })
}

resource "aws_iam_role_policy" "rotate" {
  for_each = local.rotation_role_names

  name = "rotate-edge-key-and-rotating-keys"
  role = aws_iam_role.rotate[each.key].id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        # Metadata only, never values. DescribeParameters has no resource-level permissions.
        Sid      = "ListKeyMetadata"
        Effect   = "Allow"
        Action   = ["ssm:DescribeParameters"]
        Resource = "*"
      },
      {
        # Write and delete, never read.
        Sid      = "StageAndRetireRotatingKeys"
        Effect   = "Allow"
        Action   = ["ssm:PutParameter", "ssm:DeleteParameter"]
        Resource = local.rotation_key_arns[each.key]
      },
      {
        Sid      = "Alert"
        Effect   = "Allow"
        Action   = ["sns:Publish"]
        Resource = "arn:aws:sns:${var.region}:${var.account_id}:${var.name_prefix}-${each.key}-alarms"
      },
      {
        # Keys are staged under a new kid and never replaced. The condition key is not verified; see the runbook.
        Sid      = "DenyOverwritingKeys"
        Effect   = "Deny"
        Action   = ["ssm:PutParameter"]
        Resource = local.rotation_key_arns[each.key]
        Condition = {
          Bool = { "ssm:Overwrite" = "true" }
        }
      },
      {
        Sid      = "DenyReadingKeys"
        Effect   = "Deny"
        Action   = ["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath", "ssm:GetParameterHistory", "kms:Decrypt"]
        Resource = "*"
      },
      {
        # The client secret is entered in the Alexa developer console by the owner and stays manual.
        Sid      = "DenyManualKeys"
        Effect   = "Deny"
        Action   = ["ssm:*"]
        Resource = local.rotation_manual_arns[each.key]
      },
    ]
  })
}

# State bucket. Encrypted with the S3-managed key (no customer-managed KMS key:
# that would cost money), versioned, private, TLS only, readable by the deploy
# role, the read-only plan role and the named recovery principals only.
#trivy:ignore:AVD-AWS-0089 Server access logging needs a second bucket with its own lifecycle; the state bucket is already limited to two named principals by its policy, and extra storage is avoided on purpose.
resource "aws_s3_bucket" "state" {
  bucket = var.state_bucket_name
  tags   = var.tags
}

resource "aws_s3_bucket_ownership_controls" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_versioning" "state" {
  bucket = aws_s3_bucket.state.id

  versioning_configuration {
    status = "Enabled"
  }
}

#trivy:ignore:AVD-AWS-0132 A customer-managed KMS key costs money and ADR 0001 allows Always Free only; SSE-S3 (AES256) is used.
resource "aws_s3_bucket_server_side_encryption_configuration" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_public_access_block" "state" {
  bucket = aws_s3_bucket.state.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_lifecycle_configuration" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    id     = "expire-old-state-versions"
    status = "Enabled"

    filter {}

    noncurrent_version_expiration {
      noncurrent_days = var.state_noncurrent_version_days
    }

    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }

  depends_on = [aws_s3_bucket_versioning.state]
}

resource "aws_s3_bucket_policy" "state" {
  bucket = aws_s3_bucket.state.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid       = "DenyInsecureTransport"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      },
      {
        Sid       = "DenyEveryoneButDeployAndPlanRolesAndNamedPrincipals"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
        Condition = {
          StringNotEquals = {
            "aws:PrincipalArn" = concat([aws_iam_role.deploy.arn, aws_iam_role.plan.arn], var.state_access_principal_arns)
          }
        }
      },
    ]
  })

  depends_on = [aws_s3_bucket_public_access_block.state]
}
