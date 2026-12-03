output "dashboard_name" {
  description = "Name of the dashboard."
  value       = aws_cloudwatch_dashboard.this.dashboard_name
}

output "dashboard_body" {
  description = "JSON body of the dashboard."
  value       = aws_cloudwatch_dashboard.this.dashboard_body
}
