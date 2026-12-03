variable "account_id" {
  description = "AWS account id (12 digits)."
  type        = string

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "account_id must be 12 digits."
  }
}

variable "region" {
  description = "The one region everything of this repository lives in. Every regional ARN in the policies names it; there is no wildcard region."
  type        = string

  validation {
    condition     = can(regex("^[a-z]{2}(-[a-z]+)+-[0-9]$", var.region))
    error_message = "region must be a region name."
  }
}

variable "name_prefix" {
  description = "Prefix of every resource the deploy role may manage. Must match the name_prefix of the instance and edge modules. Another project in the same account uses another prefix, which is what keeps the two deploy roles apart."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,30}$", var.name_prefix))
    error_message = "name_prefix must be 3-31 characters: lowercase letters, digits and hyphens, starting with a letter."
  }
}

variable "key_path_prefix" {
  description = "Root of the SSM parameter paths that hold keys, without a trailing slash. Null derives /<name_prefix>. The deploy role is denied reading it."
  type        = string
  default     = null

  validation {
    condition     = var.key_path_prefix == null ? true : can(regex("^/[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$", var.key_path_prefix))
    error_message = "key_path_prefix must start with / and must not end with /."
  }
}

variable "github_owner" {
  description = "Login of the GitHub owner (user or organisation) of the repository, as it appears in the subject claim."
  type        = string

  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9-]*$", var.github_owner))
    error_message = "github_owner must be a GitHub login: letters, digits and hyphens."
  }
}

variable "github_repository" {
  description = "Name of the GitHub repository allowed to deploy, without the owner, as it appears in the subject claim."
  type        = string

  validation {
    condition     = can(regex("^[A-Za-z0-9._-]+$", var.github_repository))
    error_message = "github_repository must be a repository name: letters, digits, dot, underscore and hyphen."
  }
}

variable "github_repository_id" {
  description = "Numeric id of the GitHub repository allowed to deploy (immutable, survives renames). Look it up with: gh api repos/OWNER/REPO --jq .id"
  type        = string

  validation {
    condition     = can(regex("^[0-9]+$", var.github_repository_id))
    error_message = "github_repository_id must be the numeric repository id."
  }
}

variable "github_owner_id" {
  description = "Numeric id of the GitHub owner (user or organisation) of the repository. Look it up with: gh api repos/OWNER/REPO --jq .owner.id"
  type        = string

  validation {
    condition     = can(regex("^[0-9]+$", var.github_owner_id))
    error_message = "github_owner_id must be the numeric owner id."
  }
}

variable "github_environment" {
  description = "Name of the protected GitHub environment (with a required reviewer) a deploy job must run in."
  type        = string
  default     = "production"

  validation {
    condition     = can(regex("^[A-Za-z0-9._-]+$", var.github_environment))
    error_message = "github_environment must be a plain environment name without wildcards or colons."
  }
}

variable "github_plan_environment" {
  description = "Name of the GitHub environment (no required reviewer, main only) the read-only plan job runs in. Its subject is the only one the plan role trusts. Must differ from github_environment, or the plan job could assume the deploy role."
  type        = string
  default     = "plan"

  validation {
    condition     = can(regex("^[A-Za-z0-9._-]+$", var.github_plan_environment))
    error_message = "github_plan_environment must be a plain environment name without wildcards or colons."
  }

  validation {
    condition     = var.github_plan_environment != var.github_environment
    error_message = "github_plan_environment must differ from github_environment: the two roles are told apart by the environment in the subject claim."
  }
}

variable "state_bucket_name" {
  description = "Globally unique name of the S3 bucket for the OpenTofu state of this repository."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$", var.state_bucket_name))
    error_message = "state_bucket_name must be a valid S3 bucket name."
  }
}

variable "state_access_principal_arns" {
  description = "IAM principals (besides the deploy role and the plan role) that may read the state bucket, for example the owner's admin role for recovery. Everyone else is denied by the bucket policy, so include at least the identity that runs the bootstrap."
  type        = list(string)

  validation {
    condition     = length(var.state_access_principal_arns) > 0
    error_message = "Name at least the principal that runs the bootstrap, or the bucket policy would lock everyone out."
  }
}

variable "state_noncurrent_version_days" {
  description = "Days after which old state versions expire. Native locking adds object versions, so a lifecycle rule keeps the count bounded."
  type        = number
  default     = 90
}

variable "tags" {
  description = "Tags for every taggable resource."
  type        = map(string)
  default     = {}
}

variable "rotation_apps" {
  description = "App ids that get a key rotation role. One role per app, trusted from the GitHub environment rotation-APP. Empty means no rotation role."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for app in var.rotation_apps : can(regex("^[a-z][a-z0-9-]{1,23}$", app))]) && length(distinct(var.rotation_apps)) == length(var.rotation_apps)
    error_message = "rotation_apps must be unique app ids: 2-24 characters, lower case letters, digits and hyphens, starting with a letter."
  }
}

variable "rotation_key_types" {
  description = "Key types (path elements under /<prefix>/<app>/) that the rotation role may stage and retire. Default per ADR 0001 section 11: the link key and the token key."
  type        = list(string)
  default     = ["link", "token"]

  validation {
    condition     = length(var.rotation_key_types) > 0 && alltrue([for t in var.rotation_key_types : can(regex("^[a-z0-9]+(-[a-z0-9]+)*$", t))])
    error_message = "Key types must be non-empty lowercase words joined by hyphens."
  }
}

variable "manual_key_types" {
  description = "Key types that stay manual: every SSM action on them is denied to the rotation role. Default per ADR 0001 section 4: the Alexa client secret."
  type        = list(string)
  default     = ["client-secret"]

  validation {
    condition     = alltrue([for t in var.manual_key_types : can(regex("^[a-z0-9]+(-[a-z0-9]+)*$", t))]) && length(setintersection(var.manual_key_types, var.rotation_key_types)) == 0
    error_message = "Manual key types must be lowercase words joined by hyphens and must not also be rotation key types."
  }
}
