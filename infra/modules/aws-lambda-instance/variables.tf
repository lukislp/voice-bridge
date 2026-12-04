variable "app_id" {
  description = "Identifier of the app this instance serves. Only used to build names and paths; the module never branches on its value."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,23}$", var.app_id))
    error_message = "app_id must be 2-24 characters: lowercase letters, digits and hyphens, starting with a letter."
  }
}

variable "region" {
  description = "AWS region this instance lives in. Must match the region of the provider passed to the module."
  type        = string
}

variable "account_id" {
  description = "AWS account id (12 digits), used to build ARNs without a data source."
  type        = string

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "account_id must be 12 digits."
  }
}

variable "name_prefix" {
  description = "Prefix of every named resource. The account baseline scopes the deploy role to this prefix."
  type        = string
}

variable "ssm_path_prefix" {
  description = "SSM parameter path that holds this instance's keys, without a trailing slash. Null derives /<name_prefix>/<app_id>. The execution roles can read this path and nothing else."
  type        = string
  default     = null

  validation {
    condition     = var.ssm_path_prefix == null ? true : can(regex("^/[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$", var.ssm_path_prefix))
    error_message = "ssm_path_prefix must start with / and must not end with /."
  }
}

variable "profile_path" {
  description = "Location of the reviewed instance profile inside the deployment package. Handed to the binary as a path, never as content."
  type        = string
}

variable "link_host" {
  description = "The public host name of the account-linking endpoints: the authority of the URL the voice platform and the user's browser call, lower case, without a port when it is the default one of https. Handed to the binary as VB_LINK_HOST."
  type        = string

  validation {
    condition = (
      length(var.link_host) <= 253
      && can(regex("^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(:[0-9]{1,5})?$", var.link_host))
      && !endswith(var.link_host, ":443")
    )
    error_message = "link_host must be a lower-case host name of at least two labels, optionally with a port that is not 443 (for example voice.example.org)."
  }
}

variable "skill_id" {
  description = "Id of the one skill the skill function accepts (amzn1.ask.skill.<uuid>). It is the event_source_token of the Alexa Skills Kit trigger, so no other skill can invoke the function. It is public, not a secret."
  type        = string

  validation {
    condition     = can(regex("^amzn1\\.ask\\.skill\\.[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", var.skill_id))
    error_message = "skill_id must look like amzn1.ask.skill.<uuid> (lower-case hexadecimal)."
  }
}

variable "package_path" {
  description = "Path of the prebuilt deployment zip (linux/arm64 binary named after the handler). This module does not build."
  type        = string
}

variable "package_hash" {
  description = "Base64 SHA-256 of the zip, as the provider expects it. Passed in so plan does not need to read the file."
  type        = string
}

variable "handler" {
  description = "Handler (file name of the binary inside the zip) for the provided.al2023 runtime."
  type        = string
  default     = "bootstrap"
}

variable "web_adapter_layer_version" {
  description = "Version of the official Lambda Web Adapter arm64 layer (account 753240598075, same ARN pattern in every region)."
  type        = number
  default     = 30
}

variable "edge_principal_arn" {
  description = "ARN of the IAM user the Cloudflare Worker signs with. The only principal allowed to invoke the link function URL."
  type        = string
}

variable "skill_reserved_concurrency" {
  description = "Reserved concurrency of the skill function (>= 1), or null for none. Needs the account quota raised first; without a reservation the throttle metric on the dashboard is the only signal (ADR 0001, section 12)."
  type        = number
  default     = null

  validation {
    condition     = var.skill_reserved_concurrency == null ? true : var.skill_reserved_concurrency >= 1
    error_message = "Reserved concurrency must be at least 1 or null; 0 would switch the function off."
  }
}

variable "link_reserved_concurrency" {
  description = "Reserved concurrency of the link function (>= 1), or null for none. Separate from the skill function so a flood of linking calls cannot starve skill requests."
  type        = number
  default     = null

  validation {
    condition     = var.link_reserved_concurrency == null ? true : var.link_reserved_concurrency >= 1
    error_message = "Reserved concurrency must be at least 1 or null; 0 would switch the function off."
  }
}

variable "memory_size" {
  description = "Memory in MB of both functions (ADR 0001, section 12: 128)."
  type        = number
  default     = 128
}

variable "skill_timeout_seconds" {
  description = "Timeout in seconds of the skill function. Alexa waits about 8 seconds for a skill response (ADR 0001, section 9.3), the request budget is 6."
  type        = number
  default     = 7

  validation {
    condition     = var.skill_timeout_seconds >= 1 && var.skill_timeout_seconds <= 8
    error_message = "The skill function must time out before Alexa gives up: 1 to 8 seconds."
  }
}

variable "link_timeout_seconds" {
  description = "Timeout in seconds of the link function. It must exceed the profile's timeouts.link_budget_ms (the function answers its own pages within that budget) and stay at or below the Worker's upstream_timeout_ms (10 s). The token endpoint has its own 4 s deadline inside it, for Amazon's 4.5 seconds (ADR 0001, section 6)."
  type        = number
  default     = 10

  validation {
    condition     = var.link_timeout_seconds >= 1 && var.link_timeout_seconds <= 10
    error_message = "link_timeout_seconds must be between 1 and 10."
  }
}

variable "error_threshold" {
  description = "Number of function errors within 5 minutes at which the Errors alarm of a function fires."
  type        = number
  default     = 3
}

variable "alarm_action_arns" {
  description = "ARNs (an SNS topic in the same region) notified when an alarm fires. Empty means the alarms only change state."
  type        = list(string)
  default     = []
}

variable "alarm_email" {
  description = "E-mail address that receives the alarm notifications. Empty (the default) creates no topic and no subscription. Sensitive: never committed, shown as (sensitive value) in plans. AWS mails a confirmation link that the recipient must click once."
  type        = string
  default     = ""
  sensitive   = true

  validation {
    condition     = var.alarm_email == "" || can(regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$", var.alarm_email))
    error_message = "alarm_email must be empty or an e-mail address."
  }
}

variable "permissions_boundary_arn" {
  description = "ARN of the customer-managed boundary policy every execution role carries (created by the account baseline). The deploy role may only create roles with this boundary."
  type        = string

  validation {
    condition     = can(regex("^arn:aws:iam::[0-9]{12}:policy/.+$", var.permissions_boundary_arn))
    error_message = "permissions_boundary_arn must be the ARN of a customer-managed IAM policy."
  }
}

variable "skill_key_types" {
  description = "Key types (path elements under the instance path) the skill function may read. Default per ADR 0001 section 4: the token key only."
  type        = list(string)
  default     = ["token"]

  validation {
    condition     = length(var.skill_key_types) > 0 && alltrue([for t in var.skill_key_types : can(regex("^[a-z0-9]+(-[a-z0-9]+)*$", t))])
    error_message = "Key types must be non-empty lowercase words joined by hyphens."
  }
}

variable "link_key_types" {
  description = "Key types the link function may read. Default per ADR 0001 section 4: the link key, the token key and the client secret."
  type        = list(string)
  default     = ["link", "token", "client-secret"]

  validation {
    condition     = length(var.link_key_types) > 0 && alltrue([for t in var.link_key_types : can(regex("^[a-z0-9]+(-[a-z0-9]+)*$", t))])
    error_message = "Key types must be non-empty lowercase words joined by hyphens."
  }
}

variable "tags" {
  description = "Tags for every taggable resource."
  type        = map(string)
  default     = {}
}
