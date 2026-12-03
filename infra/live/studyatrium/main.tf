locals {
  tags = {
    app       = var.app_id
    component = var.name_prefix
    managedBy = "opentofu"
  }
  # Created by the app-scoped bootstrap; computed from the account id and prefix so
  # no data source is needed. The deploy role can only create roles and users
  # that carry these.
  execution_boundary_arn = "arn:aws:iam::${var.account_id}:policy/${var.name_prefix}-boundary-exec"
  edge_boundary_arn      = "arn:aws:iam::${var.account_id}:policy/${var.name_prefix}-boundary-edge"
}

module "instance" {
  source = "../../modules/aws-lambda-instance"

  app_id                     = var.app_id
  region                     = var.region
  account_id                 = var.account_id
  name_prefix                = var.name_prefix
  profile_path               = var.profile_path
  link_host                  = var.link_host
  skill_id                   = var.skill_id
  package_path               = var.package_path
  package_hash               = var.package_hash
  edge_principal_arn         = module.edge.user_arn
  permissions_boundary_arn   = local.execution_boundary_arn
  skill_reserved_concurrency = var.skill_reserved_concurrency
  link_reserved_concurrency  = var.link_reserved_concurrency
  alarm_action_arns          = var.alarm_action_arns
  alarm_email                = var.alarm_email
}

# One dashboard for the app, in the instance's region.
module "dashboard" {
  source = "../../modules/aws-instance-dashboard"

  app_id         = var.app_id
  name_prefix    = var.name_prefix
  region         = var.region
  function_names = module.instance.function_names
}

# The Worker's identity. It may invoke the link function's URL and nothing else: the skill function
# has no URL and is not in this list.
module "edge" {
  source = "../../modules/aws-edge-principal"

  app_id                   = var.app_id
  name_prefix              = var.name_prefix
  permissions_boundary_arn = local.edge_boundary_arn
  function_arns            = [module.instance.function_arns["link"]]
}
