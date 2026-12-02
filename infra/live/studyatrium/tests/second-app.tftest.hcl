# The live directory is the template for every further app: copying it and
# changing variables is all a second app needs. The runs below execute the
# unchanged configuration with another app id and check that every derived name
# follows, with nothing left over from the first app. They also pin the wiring
# the modules cannot see: which function the edge user may invoke, the region
# rule and the boundaries.

mock_provider "aws" {
  mock_resource "aws_sns_topic" {
    defaults = {
      arn = "arn:aws:sns:eu-west-1:123456789012:voice-bridge-mock-alarms"
    }
  }
  mock_resource "aws_iam_role" {
    defaults = {
      arn = "arn:aws:iam::123456789012:role/mock"
    }
  }
  mock_resource "aws_iam_user" {
    defaults = {
      arn = "arn:aws:iam::123456789012:user/mock"
    }
  }
  mock_resource "aws_lambda_function" {
    defaults = {
      arn = "arn:aws:lambda:eu-west-1:123456789012:function:mock"
    }
  }
}

variables {
  account_id   = "123456789012"
  profile_path = "/var/task/profiles/app.json"
  link_host    = "voice.example.invalid"
  skill_id     = "amzn1.ask.skill.12345678-1234-1234-1234-123456789abc"
  package_path = "voice-bridge.zip"
  package_hash = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
}

run "first_app_gets_two_functions_and_one_edge_user" {
  command = plan

  variables {
    app_id = "studyatrium"
  }

  assert {
    condition     = output.edge_user_name == "voice-bridge-studyatrium-edge"
    error_message = "The edge user name must derive from the app id."
  }
  assert {
    condition     = output.ssm_path == "/voice-bridge/studyatrium"
    error_message = "The functions must read keys from the app's own path."
  }
  assert {
    condition     = module.instance.function_names["skill"] == "voice-bridge-studyatrium-skill" && module.instance.function_names["link"] == "voice-bridge-studyatrium-link"
    error_message = "Function names must derive from the app id."
  }
}

run "second_app_needs_only_different_variables" {
  command = plan

  variables {
    app_id   = "otherapp"
    skill_id = "amzn1.ask.skill.aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
  }

  assert {
    condition     = output.edge_user_name == "voice-bridge-otherapp-edge"
    error_message = "A second app must get its own edge user."
  }
  assert {
    condition     = output.ssm_path == "/voice-bridge/otherapp"
    error_message = "A second app must read only its own key path."
  }
  assert {
    condition     = module.instance.function_names["skill"] == "voice-bridge-otherapp-skill" && module.instance.function_names["link"] == "voice-bridge-otherapp-link"
    error_message = "A second app must get its own functions."
  }
  assert {
    condition     = module.instance.alexa_event_source_token == "amzn1.ask.skill.aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
    error_message = "A second app's skill function accepts its own skill id only."
  }
}

run "the_edge_user_may_invoke_the_link_function_and_not_the_skill_function" {
  command = plan

  variables {
    app_id = "otherapp"
  }

  assert {
    condition = alltrue([
      for s in jsondecode(module.edge.policy_json).Statement :
      toset(tolist(s.Resource)) == toset([module.instance.function_arns["link"]])
    ])
    error_message = "The Worker's identity names the link function only."
  }
  assert {
    condition     = alltrue([for s in jsondecode(module.edge.policy_json).Statement : length(tolist(s.Resource)) == 1])
    error_message = "The skill function has no function URL: the Worker's policy names one function, the link function, and not the skill function."
  }
}

run "the_region_is_eu_west_1_only" {
  command = plan

  variables {
    app_id = "otherapp"
    region = "eu-central-1"
  }

  expect_failures = [var.region]
}

run "alarm_quota_is_reported_so_it_can_be_budgeted_across_apps" {
  command = plan

  variables {
    app_id = "otherapp"
  }

  assert {
    condition     = output.alarm_count == 2
    error_message = "Two alarms per app: Errors on each function."
  }
}

run "roles_and_edge_user_are_wired_to_the_baseline_boundaries" {
  command = plan

  variables {
    app_id = "otherapp"
  }

  assert {
    condition     = output.permissions_boundaries == { execution = "arn:aws:iam::123456789012:policy/voice-bridge-boundary-exec", edge = "arn:aws:iam::123456789012:policy/voice-bridge-boundary-edge" }
    error_message = "The live configuration must pass the boundary ARNs computed from account id and prefix; the instance and edge modules require them and tag every role and user with them."
  }
}

run "dashboard_and_notification_are_wired" {
  command = plan

  variables {
    app_id      = "otherapp"
    alarm_email = "alerts@example.invalid"
  }

  assert {
    condition     = output.dashboard_name == "voice-bridge-otherapp"
    error_message = "One dashboard per app."
  }
  assert {
    condition     = length(module.instance.alarm_topic_arns) == 1
    error_message = "One topic with the address as subscriber."
  }
}

run "no_subscription_until_an_address_is_supplied" {
  command = plan

  variables {
    app_id = "otherapp"
  }

  assert {
    condition     = length(module.instance.alarm_topic_arns) == 0
    error_message = "The plan stays valid without an address and creates no topic."
  }
}
