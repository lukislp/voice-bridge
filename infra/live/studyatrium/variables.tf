# Everything that differs between apps is a variable. Nothing in this directory
# names an app.

variable "app_id" {
  description = "App identifier, for example the id used in the profile and the SSM key path."
  type        = string
}

variable "account_id" {
  description = "AWS account id (12 digits). Supplied by the Deploy infra workflow from the repository secret AWS_ACCOUNT_ID (TF_VAR_account_id); not committed."
  type        = string
}

variable "region" {
  description = "The one region of this repository (ADR 0001 section 1)."
  type        = string
  default     = "eu-west-1"

  validation {
    condition     = var.region == "eu-west-1"
    error_message = "ADR 0001 section 1: eu-west-1 only. A second region needs a new ADR."
  }
}

variable "name_prefix" {
  description = "Prefix of every named resource; must equal the prefix the bootstrap scopes the deploy role to."
  type        = string
  default     = "voice-bridge"
}

variable "profile_path" {
  description = "Location of the reviewed instance profile inside the deployment package."
  type        = string
}

variable "link_host" {
  description = "The public host name of the account-linking endpoints: the name of the edge in front of the link function, lower case, without the default port. Supplied through the GitHub environment variable TF_VAR_link_host."
  type        = string
}

variable "skill_id" {
  description = "Id of the one skill the skill function accepts (amzn1.ask.skill.<uuid>). Public, not a secret. Supplied through the GitHub environment variable TF_VAR_skill_id."
  type        = string
}

variable "package_path" {
  description = "Path of the prebuilt deployment zip. This configuration does not build."
  type        = string
}

variable "package_hash" {
  description = "Base64 SHA-256 of the zip."
  type        = string
}

variable "skill_reserved_concurrency" {
  description = "Reserved concurrency of the skill function, or null for none (needs the account concurrency quota raised first)."
  type        = number
  default     = null
}

variable "link_reserved_concurrency" {
  description = "Reserved concurrency of the link function, or null for none."
  type        = number
  default     = null
}

variable "alarm_email" {
  description = "E-mail address that receives the alarm notifications, through one SNS topic. Supplied through the GitHub environment SECRET ALARM_EMAIL (TF_VAR_alarm_email); never committed. Sensitive, so plans and logs show (sensitive value). Empty creates no subscription. AWS mails a confirmation link that must be clicked once."
  type        = string
  default     = ""
  sensitive   = true
}

variable "alarm_action_arns" {
  description = "SNS topic ARNs notified by the two Errors alarms, in addition to the topic this configuration creates."
  type        = list(string)
  default     = []
}
