output "user_arn" {
  description = "ARN of the Worker's IAM user. The function resource policies name it as the only allowed principal."
  value       = aws_iam_user.edge.arn
}

output "user_name" {
  description = "Name of the Worker's IAM user, for the access key commands in docs/ops/aws-setup.md."
  value       = aws_iam_user.edge.name
}

output "policy_json" {
  description = "The inline policy of the Worker's user, for review and tests."
  value       = aws_iam_user_policy.invoke_function_urls.policy
}

output "user_permissions_boundary" {
  description = "The permissions boundary the user actually carries. Read back from the resource, for tests and review."
  value       = aws_iam_user.edge.permissions_boundary
}