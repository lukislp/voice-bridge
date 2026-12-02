variable "app_id" {
  description = "Identifier of the app. Only used to build the dashboard name and title."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,23}$", var.app_id))
    error_message = "app_id must be 2-24 characters: lowercase letters, digits and hyphens, starting with a letter."
  }
}

variable "name_prefix" {
  description = "Prefix of every named resource. The account baseline scopes the deploy role to this prefix."
  type        = string
}

variable "region" {
  description = "Region the dashboard is created in (the provider's region) and whose Lambda metrics it reads."
  type        = string
}

variable "function_names" {
  description = "Function names by role, for example { skill = \"...\", link = \"...\" }."
  type        = map(string)

  validation {
    condition     = toset(keys(var.function_names)) == toset(["skill", "link"])
    error_message = "function_names needs exactly the roles skill and link."
  }
}

variable "period_seconds" {
  description = "Metric period in seconds. Lambda publishes one data point per minute; 300 keeps the dashboard readable."
  type        = number
  default     = 300
}
