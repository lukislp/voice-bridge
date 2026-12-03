output "function_names" {
  description = "Function names by role (skill, link)."
  value       = { for k, f in aws_lambda_function.this : k => f.function_name }
}

output "function_arns" {
  description = "Function ARNs by role. The skill ARN is what the skill's endpoint names; the link ARN feeds the edge principal's policy."
  value       = { for k, f in aws_lambda_function.this : k => f.arn }
}

output "link_function_url" {
  description = "Function URL of the link function. It answers 403 to unsigned calls; the Worker is configured with it. The skill function has none."
  value       = aws_lambda_function_url.link.function_url
}

output "execution_role_arns" {
  description = "Execution role ARNs by role."
  value       = { for k, r in aws_iam_role.exec : k => r.arn }
}

output "ssm_path" {
  description = "SSM parameter path this instance's functions can read. The owner puts the keys here."
  value       = local.ssm_path
}

output "alarm_count" {
  description = "Number of CloudWatch alarms this instance creates, to budget the free alarm quota per account."
  value       = length(aws_cloudwatch_metric_alarm.errors)
}

output "alarm_topic_arns" {
  description = "ARN of the alarm notification topic; empty when no alarm e-mail address was given."
  value       = [for t in aws_sns_topic.alarms : t.arn]
}

output "alexa_event_source_token" {
  description = "The event source token of the Alexa Skills Kit trigger of the skill function: the one skill id it accepts."
  value       = aws_lambda_permission.alexa.event_source_token
}

output "execution_role_boundaries" {
  description = "The permissions boundary each execution role actually carries, by role. Read back from the resources, for tests and review."
  value       = { for k, r in aws_iam_role.exec : k => r.permissions_boundary }
}