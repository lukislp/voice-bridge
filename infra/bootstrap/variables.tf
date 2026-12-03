variable "account_id" {
  description = "AWS account id (12 digits)."
  type        = string
}

variable "region" {
  description = "The one region of this repository, also the region of the state bucket (ADR 0001 section 1)."
  type        = string
  default     = "eu-west-1"

  validation {
    condition     = var.region == "eu-west-1"
    error_message = "ADR 0001 section 1: eu-west-1 only. A second region needs a new ADR."
  }
}

variable "name_prefix" {
  description = "Prefix of every resource the deploy role may manage."
  type        = string
  default     = "voice-bridge"
}

variable "github_owner" {
  description = "Login of the GitHub owner of the repository."
  type        = string
}

variable "github_repository" {
  description = "Name of the GitHub repository, without the owner."
  type        = string
}

variable "github_repository_id" {
  description = "Numeric GitHub repository id."
  type        = string
}

variable "github_owner_id" {
  description = "Numeric GitHub owner id."
  type        = string
}

variable "github_environment" {
  description = "Protected GitHub environment the deploy job runs in."
  type        = string
  default     = "production"
}

variable "github_plan_environment" {
  description = "GitHub environment (no required reviewer, main only) the read-only plan job runs in. Must differ from github_environment."
  type        = string
  default     = "plan"
}

variable "state_bucket_name" {
  description = "Globally unique name of the state bucket."
  type        = string
}

variable "state_access_principal_arns" {
  description = "Principals that may read the state bucket besides the deploy role. Must include the identity running this bootstrap."
  type        = list(string)
}

variable "rotation_apps" {
  description = "App ids that get a key rotation role."
  type        = list(string)
  default     = []
}
