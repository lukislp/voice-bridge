output "link_function_url" {
  description = "Function URL of the link function. Configure it in the edge Worker."
  value       = module.instance.link_function_url
}

output "skill_function_arn" {
  description = "ARN of the skill function: the default endpoint of the skill in the Alexa developer console."
  value       = module.instance.function_arns["skill"]
}

output "edge_user_name" {
  description = "IAM user whose access key the owner creates for the Worker (docs/ops/aws-setup.md)."
  value       = module.edge.user_name
}

output "ssm_path" {
  description = "Where the owner places this app's keys."
  value       = module.instance.ssm_path
}

output "alarm_count" {
  description = "Alarms created by this app, to budget the free alarm quota per account."
  value       = module.instance.alarm_count
}

output "permissions_boundaries" {
  description = "Boundary policies the roles and the edge user actually carry, read back from the modules' resources; they must exist (bootstrap) before the first apply."
  value = {
    execution = module.instance.execution_role_boundaries
    edge      = module.edge.user_permissions_boundary
  }
}

output "dashboard_name" {
  description = "CloudWatch dashboard of this app."
  value       = module.dashboard.dashboard_name
}
