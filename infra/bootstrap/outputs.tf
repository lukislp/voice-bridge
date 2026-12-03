output "deploy_role_arn" {
  description = "Set as the environment variable AWS_DEPLOY_ROLE_ARN of the GitHub environment production."
  value       = module.baseline.deploy_role_arn
}

output "plan_role_arn" {
  description = "Set as the environment variable AWS_PLAN_ROLE_ARN of the GitHub environment plan."
  value       = module.baseline.plan_role_arn
}

output "state_bucket" {
  description = "Set as the environment variable TF_STATE_BUCKET."
  value       = module.baseline.state_bucket
}

output "oidc_provider_arn" {
  description = "The account's GitHub OIDC provider that was read (not created)."
  value       = module.baseline.oidc_provider_arn
}

output "rotation_role_arns" {
  description = "Set each as the environment variable AWS_ROTATION_ROLE_ARN of the GitHub environment rotation-APP."
  value       = module.baseline.rotation_role_arns
}
