# The one-time step that creates what everything else of this repository depends
# on: the state bucket, the deploy role, the read-only plan role and the permissions boundaries. It runs
# once, from the owner's machine, with credentials the owner already has, and
# with LOCAL state, because the remote state bucket it creates cannot hold its
# own state before it exists. Afterwards the state may be moved into that bucket
# (docs/ops/aws-setup.md).
#
# The account already has the GitHub OIDC provider and the 1 USD budget from
# another project; this bootstrap reads the provider and creates neither
# (ADR 0001, decision Q7).

provider "aws" {
  region              = var.region
  allowed_account_ids = [var.account_id]

  default_tags {
    tags = {
      component = var.name_prefix
      managedBy = "opentofu"
    }
  }
}

module "baseline" {
  source = "../modules/aws-app-baseline"

  account_id                  = var.account_id
  region                      = var.region
  name_prefix                 = var.name_prefix
  github_owner                = var.github_owner
  github_repository           = var.github_repository
  github_repository_id        = var.github_repository_id
  github_owner_id             = var.github_owner_id
  github_environment          = var.github_environment
  github_plan_environment     = var.github_plan_environment
  state_bucket_name           = var.state_bucket_name
  state_access_principal_arns = var.state_access_principal_arns
  rotation_apps               = var.rotation_apps
}
