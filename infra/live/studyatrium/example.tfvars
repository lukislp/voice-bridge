# Example values. Copy to a file outside the repository (or supply the same
# values as TF_VAR_* environment variables) and replace every placeholder.
# Nothing in this file is real.

app_id       = "studyatrium"
account_id   = "000000000000"
profile_path = "/var/task/profiles/studyatrium.json"

# The host of the account-linking endpoints: lower case, no port when it is the default one of https. A placeholder.
link_host = "voice.example.invalid"

# The skill id the Alexa developer console shows. Public, not a secret. A placeholder.
skill_id = "amzn1.ask.skill.00000000-0000-0000-0000-000000000000"

# The Deploy infra workflow builds the zip (package_source build, the default) and sets these two values itself.
# This file only needs values that pass validation for a local plan (docs/ops/aws-setup.md, section "Deploy the
# infrastructure").
package_path = "build/voice-bridge.zip"
package_hash = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

# Optional. Without them the functions have no reserved concurrency. A reservation needs the account
# concurrency quota raised first.
# skill_reserved_concurrency = 2
# link_reserved_concurrency  = 2

# The alarm e-mail address is a sensitive value that is never committed: supply it as TF_VAR_alarm_email
# (the pipeline reads the GitHub environment secret ALARM_EMAIL). Empty means no subscription.
# alarm_action_arns = ["arn:aws:sns:eu-west-1:000000000000:voice-bridge-example-alarms"]
