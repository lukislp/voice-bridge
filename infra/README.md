# infra

OpenTofu code for voice-bridge on AWS. The decisions are in
[ADR 0001](../docs/adr/0001-voice-bridge-architecture-and-contract.md), section 12 and decisions Q7, Q10, Q13 and
Q14; the owner's runbook is [docs/ops/aws-setup.md](../docs/ops/aws-setup.md). The layout mirrors the sibling
project `lukislp/push-relay`; where it differs, the table says so.

| Path | Purpose |
| --- | --- |
| `modules/aws-lambda-instance` | One app instance in `eu-west-1`: the `skill` function (Alexa Skills Kit trigger for one skill id, no URL) and the `link` function (function URL, `AWS_IAM`), execution roles, two `Errors` alarms, optional e-mail notification. |
| `modules/aws-instance-dashboard` | One CloudWatch dashboard per app showing both functions (throttles and invocations live here, not in alarms). |
| `modules/aws-edge-principal` | The per-app IAM user of the Cloudflare Worker. It may invoke the link function URL only. No access key. |
| `modules/aws-app-baseline` | Once per repository: deploy role, read-only plan role, permissions boundaries, optional rotation roles, state bucket. It reads the account's GitHub OIDC provider and creates no budget. |
| `bootstrap` | The one-time local-state run that creates the baseline. |
| `live/<app_id>` | The root configuration of one app: instance, edge principal, dashboard, the S3 backend. |
| `scripts/check-forbidden.sh` | CI guard for forbidden services, open function URLs, a second region, app names in generic code and AWS account ids in any tracked file. |
| `scripts/check-forbidden-selftest.sh` | CI proof that the guard refuses what it claims to refuse. |
| `scripts/check-workflow-roles.sh` | CI guard: in the Deploy infra workflow the plan job uses the read-only plan role (with `-lock=false`), the apply job the deploy role, and both mask the account id. |
| `scripts/check-workflow-roles-selftest.sh` | CI proof that this guard refuses what it claims to refuse. |
| `scripts/build-package.sh` | Builds the deployment zip from `cmd/<app>` and `skills/<app>/profile.json`. |

Every module has `tests/*.tftest.hcl` that pin the security properties against a mocked provider (no
credentials): `tofu -chdir=<dir> init -backend=false && tofu -chdir=<dir> test`.

## Clean architecture rule

Modules are generic: no module and no bootstrap file names an app (the guard enforces it). An app exists only as a
directory under `live/`, which holds variables and wiring and no app name. App-specific facts (skill id, link host,
profile) are variables.

## Differences from the sibling project

- One region (`eu-west-1`). No secondary instance, no provider alias; the guard refuses both.
- The bootstrap reads the account's GitHub OIDC provider (data source) and creates no budget; the sibling's
  baseline owns both. The two deploy roles use different prefixes (`voice-bridge-*` and `push-relay-*`), so
  neither can reach the other's roles, users or functions; a test pins this for this side.
- Two functions per instance (`skill`, `link`) from one zip; only `link` has a function URL.
- Two alarms per app (`Errors` on each function), not eight.

## Key types per function (contract with the key source of phase 1)

Parameters live at `/<name_prefix>/<app_id>/<key-type>/<kid>`. Each function's role may read, and decrypt through
SSM, only the types listed for it, and is told them in `VB_KEY_TYPES` (names only):

| Key type | `skill` | `link` |
| --- | --- | --- |
| `link` | no | yes |
| `token` | yes | yes |
| `client-secret` | no | yes |

## Environment variables of a function (proposal for the Go side)

`VB_ADDR`, `VB_LINK_HOST`, `VB_PROFILE_PATH`, `VB_KEY_SOURCE` (`ssm`), `VB_KEY_SSM_PATH`, `VB_FUNCTION` (`skill` or
`link`) and `VB_KEY_TYPES`, plus the Lambda Web Adapter's own `AWS_LAMBDA_EXEC_WRAPPER`, `AWS_LWA_PORT`,
`AWS_LWA_READINESS_CHECK_PATH` and, on the skill function only, `AWS_LWA_PASS_THROUGH_PATH=/events`, the path to
which the adapter forwards the Alexa event. These names are this PR's proposal; phase 1 either adopts them or
changes them together with `modules/aws-lambda-instance` and its test.

## Adding a second app

`live/studyatrium` is the template: it contains no app name, only variables.

1. `cp -r infra/live/studyatrium infra/live/<app_id>`. Do not edit any file.
2. Supply the variables that differ (GitHub environment variables for the pipeline, or a tfvars file outside the
   repository): `app_id`, `profile_path`, `link_host`, `skill_id`, optionally the reserved concurrency values.
3. The state key is passed at `tofu init` (`-backend-config="key=live/<app_id>/terraform.tfstate"`), so the copied
   directory needs no backend edit. The Deploy infra workflow does this from its `app` input.
4. Put the app's keys into SSM under `/voice-bridge/<app_id>/...` and create its Worker access key (runbook).

CI proves step 1 on every run: it copies `live/studyatrium`, unchanged, and validates and tests the copy.
