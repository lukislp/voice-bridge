# AWS setup runbook (owner)

This is the order in which the owner sets up the AWS side of one voice-bridge instance. The OpenTofu code is under
`infra/`; nothing in it creates accounts, keys, DNS or the skill. Nothing runs against AWS until the owner applies
the bootstrap. Decisions behind it: [ADR 0001](../adr/0001-voice-bridge-architecture-and-contract.md), section 12
and decisions Q7, Q10, Q13 and Q14. The structure follows the runbook of the sibling project `lukislp/push-relay`.

Conventions used below:

- `APP` is the app id (first app: `studyatrium`).
- `PREFIX` is `voice-bridge` (the default `name_prefix`).
- One region: `eu-west-1`. The account is the one that push-relay already uses.
- `ACCOUNT_ID` is the 12-digit id of that account. **Owner decision of 2026-12-04: the id is treated as public.** AWS
  does not consider it secret, it is in the early git history, and no security property relies on it staying hidden.
  It is still kept out of tracked files and masked in the logs, for tidiness only: the workflow reads it from the
  repository secret `AWS_ACCOUNT_ID` (section 7), which GitHub masks in every log line. CI refuses a tracked file that
  holds a 12-digit number other than an obvious placeholder (`infra/scripts/check-forbidden.sh`). Read it from your
  own credentials when a command below needs it:

  ```sh
  ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
  ```

- Commands are for a POSIX shell with the AWS CLI v2 configured with the **owner's admin identity**. The deploy role
  cannot do the steps marked "owner only" on purpose.
- No command below puts a secret on a command line, into an environment variable or into a file that is not
  removed right away. Keep it that way if you adapt them.

## 1. Account and guardrails

This account already exists and already carries the sibling project's baseline. Check, do not recreate:

1. The GitHub OIDC provider exists (the bootstrap reads it and fails if it is missing):

   ```sh
   aws iam list-open-id-connect-providers
   aws iam get-open-id-connect-provider --open-id-connect-provider-arn \
     "arn:aws:iam::$ACCOUNT_ID:oidc-provider/token.actions.githubusercontent.com" --query Url
   ```

2. The account budget (1 USD) of push-relay exists. This project adds no budget. Its cost target is 0 USD as well.
3. Do not enable API Gateway, Secrets Manager, customer-managed KMS keys, DynamoDB, NAT gateways, ECR or CloudWatch
   log groups for this project. The code does not create them and `infra/scripts/check-forbidden.sh` fails CI if it
   ever does.
4. Do not use any region but `eu-west-1`. The variables, the policies and the CI guard all refuse another one.

## 2. Concurrency quota (optional)

Reserved concurrency is optional here: the variables `skill_reserved_concurrency` and `link_reserved_concurrency`
default to none (ADR 0001, section 12). A reservation can only reserve up to *unreserved account concurrency minus
100* ([Lambda docs](https://docs.aws.amazon.com/lambda/latest/dg/configuration-concurrency.html)). Check what the
account has now:

```sh
aws lambda get-account-settings --region eu-west-1 \
  --query '{limit: AccountLimit.ConcurrentExecutions, unreserved: AccountLimit.UnreservedConcurrentExecutions}'
```

If `unreserved` is at least 100 plus the sum of the reservations you want (including push-relay's in this region),
set the two variables. Otherwise leave them unset and watch the throttle chart of the dashboard.

## 3. Bootstrap (owner only, once)

**Why a bootstrap exists.** OpenTofu keeps its state in an S3 bucket and deploys through an OIDC role. Both are
created by OpenTofu code, but neither can exist before the first run, and the first run cannot store its state in a
bucket that is not there yet. `infra/bootstrap` therefore runs once, from the owner's machine, with the owner's admin
credentials and **local** state. It creates what belongs to this repository only (decision Q7): the deploy role
(trusted for this repository only), the read-only plan role, the two permissions boundary policies (execution roles
and edge users), optional rotation roles and the state bucket. It reads the account's GitHub OIDC provider and creates
neither the provider nor a budget.

**Two roles, because a plan must not be able to change anything.** `tofu plan` runs without a reviewer's approval, so
it assumes `voice-bridge-plan`, which can only read (state, and the describe, get and list calls of the managed
services; see "What the plan role can and cannot do" at the end). Only the apply, after the reviewer has read the plan,
assumes `voice-bridge-deploy`. GitHub tells the two jobs apart by their environment: `plan` for the plan job,
`production` for the apply job. Both roles are created by this one bootstrap, so apply it before section 7.

1. Look up the immutable GitHub ids and check the subject format:

   ```sh
   gh api repos/lukislp/voice-bridge --jq '{repository_id: .id, owner_id: .owner.id}'
   gh api repos/lukislp/voice-bridge/actions/oidc/customization/sub
   ```

   The second call must show `"use_immutable_subject": true` and a `sub_claim_prefix` of the form
   `repo:OWNER@OWNER_ID/REPO@REPO_ID`. The deploy role trusts exactly `<sub_claim_prefix>:environment:production`,
   the plan role exactly `<sub_claim_prefix>:environment:plan`. If the repository still uses the classic subject
   (`repo:OWNER/REPO:...`), switch immutable subject claims on first, or the roles can never be assumed. This is a
   repository setting that only the owner changes.

2. Write a tfvars file **outside the repository** (start from `infra/bootstrap/example.tfvars`):

   ```hcl
   account_id                  = "<ACCOUNT_ID, 12 digits>"
   github_owner                = "lukislp"
   github_repository           = "voice-bridge"
   github_repository_id        = "<repository_id>"
   github_owner_id             = "<owner_id>"
   state_bucket_name           = "<globally unique bucket name>"
   state_access_principal_arns = ["<ARN of the admin role or user running this step>"]
   ```

   `state_access_principal_arns` must contain the identity that runs this step: the bucket policy denies everyone
   else, the root user included, apart from the deploy role and the plan role (which reads the state of `live/`).
   Use the role or user ARN, not a session ARN. The bucket
   name must differ from the one of push-relay: each repository has its own bucket that only its own deploy and plan
   roles can read. The plan environment's name defaults to `plan`; set `github_plan_environment` in the file only if
   you want another name (it must differ from `github_environment`), and then use that name in section 7.

3. Apply:

   ```sh
   cd infra/bootstrap
   tofu init
   tofu plan  -var-file=/path/outside/repo/bootstrap.tfvars -out=bootstrap.tfplan
   tofu apply bootstrap.tfplan
   tofu output
   ```

   Read the plan first. It should create the deploy role and the plan role with their inline policies, two boundary
   policies, and the bucket with its settings. It must not create an OIDC provider or a budget, and must not change
   anything that belongs to push-relay. The state is the local file `terraform.tfstate` in that directory (ignored by
   git). It holds no key material but it does hold the account id; keep it private.

4. Optional: move the bootstrap state into the bucket it created. Create `infra/bootstrap/backend.tf` (git-ignored):

   ```hcl
   terraform {
     backend "s3" {
       encrypt      = true
       use_lockfile = true
     }
   }
   ```

   then `tofu init -migrate-state -backend-config="bucket=<bucket>" -backend-config="region=eu-west-1" -backend-config="key=bootstrap/terraform.tfstate"`
   and delete the local state files after checking the bucket holds the state.

5. Note `deploy_role_arn`, `plan_role_arn` and `state_bucket` from `tofu output`; section 7 needs them.

**Adding permissions later.** The policies of both roles live in the baseline module, so a change to one is applied
the same way, locally, with the same tfvars file; the pipeline cannot change its own roles (the deploy role is denied
every change to both). Read the plan first: only `aws_iam_role_policy.deploy` or `aws_iam_role_policy.plan` should
change. If the first plan job is refused on a read call that the provider makes during refresh, add that Get, List or
Describe action to `aws_iam_role_policy.plan` and to the pinned list in the baseline test, in one pull request, and
re-apply the bootstrap; do not widen the role by hand.

**One condition to watch at the first deploy.** The deploy policy lets `lambda:AddPermission` name only the principals
`alexa-appkit.amazon.com` and `arn:aws:iam::<ACCOUNT_ID>:user/voice-bridge-*`, through the condition key
`lambda:Principal` (valid for `AddPermission` per the
[service authorization reference](https://docs.aws.amazon.com/service-authorization/latest/reference/list_awslambda.html)).
That the service principal is matched as written is **not verified**. If the first apply is refused on
`lambda:AddPermission`, loosen the condition in `modules/aws-app-baseline` in a follow-up pull request and re-apply
the bootstrap; do not widen the role by hand.

## 4. The skill id (owner only)

The skill function accepts exactly one skill id (the `event_source_token` of the Alexa Skills Kit trigger). The id
`amzn1.ask.skill.<uuid>` is shown in the Alexa developer console once the skill exists. The skill is created in the
console by the owner (ADR 0001, section 18, phase 4); for this step the skill only has to exist. The skill id is
public, not a secret. Keep it for the variable `TF_VAR_skill_id` in section 7. The function ARN
(`tofu output skill_function_arn` after the first deploy) is then entered as the skill's default endpoint.

## 5. Keys into SSM Parameter Store (owner only)

OpenTofu never sees a key. It only grants each function read access to its instance's parameter path. The owner
creates the parameters as `SecureString` under the AWS-managed key `alias/aws/ssm` (no customer-managed key, no
cost), in `eu-west-1` only.

### Naming scheme

```text
/PREFIX/APP/<key-type>/<kid>
```

| Key (ADR section 4) | `<key-type>` | Example parameter |
| --- | --- | --- |
| Link key | `link` | `/voice-bridge/studyatrium/link/2026120912-1` |
| Token key | `token` | `/voice-bridge/studyatrium/token/2026120912-1` |
| Alexa client secret | `client-secret` | `/voice-bridge/studyatrium/client-secret/2026120912-1` |

### Which function reads which key type

| Key type | `skill` | `link` |
| --- | --- | --- |
| `link` | no | yes |
| `token` | yes | yes |
| `client-secret` | no | yes |

Each function's role can read only the types above, under its own instance path, and decrypt only those parameters.
This is enforced twice, by the role's policy and by the permissions boundary. The role and the boundary allow one SSM
action, `ssm:GetParametersByPath`, and `kms:Decrypt` through SSM. Which resource ARN IAM evaluates for
`GetParametersByPath` on a path without a trailing slash is **not verified**: both forms stay in the policy until a
first real run shows it.

The `kid` is the last path element. Use `YYYYMMDDHH-n`: the UTC hour from which the key signs, and a counter (ADR
0001, section 11).

### Creating a key without it touching history, logs or state

Generate the key into a private temporary file, send the file to the region and remove it. The value never appears on
a command line, in an environment variable or in the shell history, and OpenTofu never reads it.

```sh
APP=studyatrium; TYPE=link; KID=2026120912-1   # active from 12:00 UTC on 2026-12-09
( umask 077
  f="$(mktemp)"
  openssl rand -base64 32 | tr -d '\n' > "$f"
  aws ssm put-parameter --region eu-west-1 --type SecureString --no-overwrite \
    --name "/voice-bridge/$APP/$TYPE/$KID" --value "file://$f" >/dev/null
  shred -u "$f" 2>/dev/null || rm -f "$f"
)
```

Repeat with `TYPE=token`. The client secret is the secret that Alexa sends at the token endpoint. It is entered in the
Alexa developer console as well, so generate it once and send the same file to SSM and to the console before removing
it. Unlike the link and token keys it is hex, not base64: Alexa sends it in HTTP Basic, which the token endpoint
form-decodes, so `+`, `/` and `=` would not survive (README, "Configuration").

```sh
APP=studyatrium; KID=2026120912-1
( umask 077
  f="$(mktemp)"
  openssl rand -hex 32 | tr -d '\n' > "$f"
  aws ssm put-parameter --region eu-west-1 --type SecureString --no-overwrite \
    --name "/voice-bridge/$APP/client-secret/$KID" --value "file://$f" >/dev/null
  # Copy the content of the file into the console's account linking form now, from a viewer you trust.
  echo "Client secret file: $f"
  read -r -p "Press Enter once the console holds the secret; the file is removed then. " _
  shred -u "$f" 2>/dev/null || rm -f "$f"
)
```

Verify without printing a value:

```sh
aws ssm get-parameters-by-path --region eu-west-1 --path "/voice-bridge/$APP" --recursive \
  --query 'Parameters[].[Name,Type,Version]' --output text
```

The query selects metadata only, and `--with-decryption` is not set, so no value is printed. Do not add `--debug`: it
can print request bodies. Whether CloudTrail records the value of a `PutParameter` call was **not verified** here;
check the event once before you rely on it.

### Rotation

The link and token keys rotate every 90 days with the kid and activation hour approach of ADR 0001, section 11, by
the rotation tool (`tools/rotate`, [docs/rotation-tool.md](../rotation-tool.md)) and its workflow `Rotate keys`. The
steps that let it run are in section 10. The first key set of each type (the commands above) is always created by
hand: the tool refuses to start from nothing.

Rotating by hand stays possible as a fallback: create the new key under a new `kid` at least two hours ahead, never
reuse a `kid`, and delete the old parameter only after its retire window: one day after the successor's activation
for the link key, 372 days for the token key (a refresh token lives 365 days from its last use, plus a 7-day
margin). The client secret stays manual: add the new one under a new `kid`, enter it in the console, delete the old
one once the console shows the new one.

### If a key is lost or exposed

Nothing else holds a copy: a key that is gone from Parameter Store cannot be recovered, only replaced. What a user
notices depends on the type (ADR 0001, section 11 has the activation rules):

| Key | Effect of losing it | Recovery |
| --- | --- | --- |
| `token` (every kid of it) | Every access and refresh token fails verification: all users link again in the Alexa app. | Create a new token key as above, with a kid whose hour has already begun; the functions pick it up as ADR 0001, section 11 describes. |
| `link` | Linking in progress fails and starts over; linked users are not affected. | Create a new link key as above. |
| `client-secret` | The link function refuses Alexa's token calls. | Create a new one under a new `kid`, enter it in the Alexa console, delete the old one. |

One kid of a type that has a successor can be deleted without effect once its retire window is over. If a key was
**exposed** rather than lost, treat it as lost: create the successor first, then delete the exposed parameter (for
the token key, users link again). A rotation that deleted the token keys by mistake is the same case: find the run in
the Actions tab, create the new token key by hand, and tell users to link again. The rotation tool plans from the
kids it finds ([docs/rotation-tool.md](../rotation-tool.md)), so a dry run shows what it does next.

## 6. Deploy the infrastructure

Configure the two GitHub environments first (section 7), then run the workflow **Deploy infra** (`workflow_dispatch`)
for `APP`. The plan job runs at once with the read-only plan role (it needs no approval: it cannot change anything),
the reviewer reads its output, and approves the apply job in the `production` environment, which applies the saved
plan with the deploy role.

The workflow input `package_source` is `build` (the default) or `stub`. `build` runs
`infra/scripts/build-package.sh`: `./cmd/APP` is compiled for `linux/arm64` with `CGO_ENABLED=0`, `-trimpath` and no
build id or VCS stamp, stored as `bootstrap` in a zip together with `skills/APP/profile.json` at the path
`TF_VAR_profile_path` names, and the base64 SHA-256 of the zip is handed to OpenTofu. It stops when `cmd/APP` or the
profile does not exist, and the workflow fails early with a clear message when `go.mod` is missing. Use `build` for
every real deploy. `stub` is an inert placeholder that answers nothing: it exists only for a first deploy before the
binary does, and choosing it on a live instance takes the skill down.

The workflow is inert until section 7 is done: both jobs refuse to start while a variable is missing, and the roles
they would assume do not exist before the bootstrap.

## 7. GitHub environments (plan and production), variables, secrets

Run once, as the repository owner, **after** the bootstrap (section 3), which creates both roles. Two environments,
because the two roles trust two different subjects:

| Environment | Job | Role | Reviewer | Branch |
| --- | --- | --- | --- | --- |
| `plan` | plan | `voice-bridge-plan` (read-only) | none | `main` only |
| `production` | apply | `voice-bridge-deploy` | required | `main` only |

The names must match the bootstrap (`github_plan_environment`, default `plan`, and `github_environment`, default
`production`): each role's trust policy requires that exact environment. Create them **before** the first workflow
run: a workflow that names a missing environment creates it without a reviewer or a branch limit.

```sh
OWNER_ID=$(gh api repos/lukislp/voice-bridge --jq .owner.id)

# production: required reviewer, deployments only from main.
# With a single maintainer, prevent_self_review has to be false, or nobody can
# approve. The environment still blocks forks and other branches.
gh api -X PUT repos/lukislp/voice-bridge/environments/production --input - <<JSON
{
  "reviewers": [{ "type": "User", "id": $OWNER_ID }],
  "prevent_self_review": false,
  "deployment_branch_policy": { "protected_branches": false, "custom_branch_policies": true }
}
JSON
gh api -X POST repos/lukislp/voice-bridge/environments/production/deployment-branch-policies \
  -f name=main -f type=branch

# plan: no reviewer (the role can only read), still only from main.
gh api -X PUT repos/lukislp/voice-bridge/environments/plan --input - <<JSON
{
  "deployment_branch_policy": { "protected_branches": false, "custom_branch_policies": true }
}
JSON
gh api -X POST repos/lukislp/voice-bridge/environments/plan/deployment-branch-policies \
  -f name=main -f type=branch

# The role ARNs differ per environment, so they are environment variables.
gh variable set AWS_PLAN_ROLE_ARN   --env plan       --body "<plan_role_arn>"
gh variable set AWS_DEPLOY_ROLE_ARN --env production --body "<deploy_role_arn>"

# Everything else both jobs need is a REPOSITORY variable (no --env), so it is set once. Not secrets: none of
# these is sensitive. Do not also set one of them per environment: an environment variable overrides it.
gh variable set AWS_REGION          --body "eu-west-1"
gh variable set TF_STATE_BUCKET     --body "<state_bucket>"
# The account id is a repository SECRET (see below), read from your own credentials, never typed. --body puts it
# on the command line; it is not sensitive, so that is acceptable here.
gh secret set AWS_ACCOUNT_ID       --body "$(aws sts get-caller-identity --query Account --output text)"
# Where the profile lies in the package: a Lambda package is unpacked to /var/task.
gh variable set TF_VAR_profile_path --body "/var/task/profiles/<APP>.json"
# The host of the account-linking endpoints: lower case, no port. The Worker's host.
gh variable set TF_VAR_link_host    --body "<link host, for example voice.example.org>"
# The skill id of section 4.
gh variable set TF_VAR_skill_id     --body "amzn1.ask.skill.<uuid>"
# Optional (section 2); leave unset for none:
# gh variable set TF_VAR_skill_reserved_concurrency --body "2"
# gh variable set TF_VAR_link_reserved_concurrency  --body "2"
```

The account id is a repository secret (`AWS_ACCOUNT_ID`, not a variable and not per environment) although AWS does not
count it as one; it is treated as public (see the conventions at the top) and the secret is a tidiness measure. A
variable is printed in the header of every step from the first one on (the job's environment), before any
`::add-mask::` step can run, and the first deploy showed the id there in the public logs. A secret is masked by
GitHub in every line from the start, including inside role ARNs. The bootstrap tfvars file (section 3) is the
other place it lives, outside the repository. Security never relies on the id being unknown.

The pipeline authenticates through OIDC only; AWS credentials are never stored. Until these variables exist, the
workflow stops at its first steps, and without the passphrase secret the plan job stops before it signs in to AWS.

Two **environment secrets**, one required and one optional, set in **both** environments (the plan job encrypts the
saved plan, the apply job decrypts it). They are secrets, not variables, because the repository and its Actions logs
are public:

```sh
# REQUIRED, the SAME value in both environments. Encrypts the saved plan. A saved plan contains every variable
# value, and the workflow uploads it as an artifact that anyone who can read the repository can download. 24 or more
# letters and digits. The plan job fails without it, whether or not ALARM_EMAIL is set. This generates 32 hex
# characters and sends them to both environments without printing them (bash):
openssl rand -hex 16 | tr -d '\n' \
  | tee >(gh secret set PLAN_ENCRYPTION_PASSPHRASE --env plan) \
  | gh secret set PLAN_ENCRYPTION_PASSPHRASE --env production
# Optional, the same address in both. Address of the alarm e-mail subscription. Read as TF_VAR_alarm_email; the
# variable is sensitive, so plans and logs show "(sensitive value)". Without it no topic and no subscription are
# created.
gh secret set ALARM_EMAIL --env plan
gh secret set ALARM_EMAIL --env production
```

`gh secret set` without `--body` reads the value from standard input (or asks for it on a terminal), so it stays out
of the shell history. If the plan job's decryption fails in the apply job, the two passphrases differ: set both again.
AWS sends a confirmation e-mail; the subscription stays pending, and no alarm mail is delivered, until the link is
clicked.

## 8. Monitoring: dashboard and alarms

Each app gets one CloudWatch dashboard `voice-bridge-APP` in `eu-west-1`: one row per metric (Invocations, Errors,
Throttles as sums, Duration as p50 and p99, ConcurrentExecutions as maximum), the `skill` function on the left and
`link` on the right. It uses built-in Lambda metrics only: no log group, no custom metric. Throttles and invocations
are shown there and are not alarms (decision Q14).

Exactly two alarms per app (5-minute period, `treat_missing_data = notBreaching`):

| Alarm | Fires when | Why |
| --- | --- | --- |
| `voice-bridge-APP-skill-errors` | Errors >= 3 | A crash, timeout or failed start of the skill function. A request that fails verification returns an error by design and counts too. |
| `voice-bridge-APP-link-errors` | Errors >= 3 | The same for the link function. A typed answer such as `invalid_grant` is a successful invocation. |

Free-tier bookkeeping: the account's free quota is 10 alarms and 3 dashboards. push-relay uses 8 alarms, this project
2: together exactly 10. A further app of either project needs paid alarms or fewer alarms elsewhere. Before adding
one, add up `tofu output alarm_count` of every app of both projects.

## 9. The Worker's access key (owner only)

The Worker signs requests with the access key of the IAM user `PREFIX-APP-edge`, created by OpenTofu without a key (a
key resource would put the secret into the state). The deploy role is explicitly denied `iam:CreateAccessKey`, so
only the owner can do this: the rotation role holds no access key right either.
The Worker (`edge/`) exists and takes the key as its secret `AWS_CREDENTIALS` (a JSON object with the members
`access_key_id` and `secret_access_key`; see `docs/ops/cloudflare-setup.md`, section 3). The key is handed over with
`wrangler secret bulk` from a private temporary file that is removed at once, without an intermediate variable, history
entry or log line. Run it from `edge/`; `wrangler.APP.json` is the Worker configuration of the app:

```sh
U=voice-bridge-studyatrium-edge
( umask 077
  f="$(mktemp)"
  aws iam create-access-key --user-name "$U" --output json \
    | jq -c '{AWS_CREDENTIALS: ({access_key_id: .AccessKey.AccessKeyId, secret_access_key: .AccessKey.SecretAccessKey} | tojson)}' \
    > "$f"
  pnpm exec wrangler secret bulk "$f" -c wrangler.studyatrium.json
  shred -u "$f" 2>/dev/null || rm -f "$f"
)
```

Check `/healthz` of the Worker: its `credential` fingerprint must show the new key. An IAM user can hold two keys, so a
manual rotation has no gap: create the second key, hand it over, check that signed calls work and the fingerprint
changed, set the old key `Inactive`, delete it after a day without errors.

## 10. Key rotation role (optional, owner only)

The bootstrap can create one rotation role per app (`rotation_apps`), trusted from the GitHub environment
`rotation-APP`. The deploy role cannot create it (it may not touch access keys, on purpose). The rotation tool
(`tools/rotate`) and the `Rotate keys` workflow use it for the **link and token keys only**. What the role can do,
and nothing else (these are the four calls the tool makes): write and delete, never read, `/PREFIX/APP/{link,token}/*`
(`PutParameter`, `DeleteParameter`); list parameter names (the tool lists the kids with `DescribeParameters`, which
returns names and types, never a value); publish to the alarm topic `PREFIX-APP-alarms`. It holds no IAM, Lambda or
access key right: the tool does not rotate the edge credential (see [docs/rotation-tool.md](../rotation-tool.md)),
so that right comes with the edge rotation, not before. It is denied overwriting a key parameter, every SSM read and
`kms:Decrypt`, and every SSM action on `client-secret`. The deploy role is denied every change to it. The tool needs
no permission that the role lacks. After a change to the role's policy, the owner applies the bootstrap again
(section 3).

**Who can assume the role.** The trust names the repository and owner by id, the environment `rotation-APP` and the
workflow `rotate-keys.yml` on `main` (the OIDC claim `job_workflow_ref`). The tool is built from the checked-out
commit of `main` and runs with the role, so whoever can merge to `main` can change what runs with it; the role limits
the damage (it cannot read a key, overwrite one or touch the client secret) but it can still delete the token keys,
which makes every user link again, or stage a key. Keep merges to `main` reviewed by you: a ruleset that requires code
owner review for `.github/`, `tools/`, `infra/` and `go.mod`, the bot App not in the bypass list, and the bot's App
key stored as a secret of an environment limited to `main` rather than of the repository.

Steps, in this order. Do them after the first key set of each type exists (section 5) and the functions run with
`VB_KEY_SOURCE=ssm`:

1. **Create the GitHub environment** `rotation-APP` first, limited to `main`, without a required reviewer. A workflow
   that names an environment creates it when it does not exist, without a branch policy, so the environment must exist
   with its policy before the role that trusts it does:

   ```sh
   gh api -X PUT repos/lukislp/voice-bridge/environments/rotation-studyatrium --input - <<'JSON'
   { "deployment_branch_policy": { "protected_branches": false, "custom_branch_policies": true } }
   JSON
   gh api -X POST repos/lukislp/voice-bridge/environments/rotation-studyatrium/deployment-branch-policies \
     -f name=main -f type=branch
   ```

2. **Create the role.** Add `rotation_apps = ["studyatrium"]` to the bootstrap tfvars file, plan and apply as in
   section 3. The plan should add the role and its policy and change only `aws_iam_role_policy.deploy` (the new deny
   on the rotation role). Note the output `rotation_role_arns`. Give the environment the role ARN as an environment
   **secret** (not sensitive, but a variable would be printed in the header of every step before anything can mask
   it, and it contains the account id), and set the app list:

   ```sh
   gh secret set AWS_ROTATION_ROLE_ARN --env rotation-studyatrium --body "<rotation_role_arns[studyatrium]>"
   gh variable set ROTATION_APPS --body '["studyatrium"]'
   ```


   Do **not** set `ROTATION_SCHEDULE_ENABLED` yet: without it the daily schedule does nothing.
3. **Dry run.** Actions, `Rotate keys`, Run workflow from `main` with the defaults (`dry_run` on, `force` none). The job
   summary lists the kids it found and what it would do, with no value. A first install shows `not due` for both types.
4. **First real rotation, watched.** Run it with `dry_run` off, `force` `link` and `lead_hours` `2`. It stages
   a new link key that activates at the next full hour at least two hours ahead. Check in the console or with the
   verify command of section 5 (names only) that the new kid exists, and that the functions still answer. After the
   activation hour run the dry run again: the new kid is the current one. A day later retire the old link kid by hand:
   the schedule is switched on only in step 6, so nothing does it yet. Run `Rotate keys` again by manual dispatch with
   `dry_run` off and `force` `none` (the planner deletes the old kid once its successor has been active for a day).
   Repeat the staging and the checks with `force` `token`. The old token kid stays 372 days after its successor
   activates, so its retire is not part of this walk-through: after step 6 the daily schedule deletes it when the time
   comes.
5. **Record the two points that this runbook cannot verify from the outside** (they decide whether the role needs one
   more permission): that `PutParameter` of a `SecureString` under the AWS-managed key `alias/aws/ssm` works without an
   identity-policy `kms:Encrypt` (if the run fails with an access denied on the write, add `kms:Encrypt` with
   `kms:ViaService` and `kms:EncryptionContext:PARAMETER_ARN` limited to the two key paths, in the bootstrap, with a
   `tftest`), and that the `ssm:Overwrite` condition key is evaluated as documented (the tool never overwrites anyway).
6. **Switch the schedule on:** `gh variable set ROTATION_SCHEDULE_ENABLED --body true`. The workflow then runs daily at
   03:17 UTC and acts only when a key is due (90 days) or a retire window is over. A failed run fails the job (GitHub
   mails the owner) and publishes a fixed text to the alarm topic when it exists. GitHub turns scheduled workflows off
   after 60 days without repository activity: the run warns after 45 days, and a calendar reminder at 100 days since
   the last run is the backstop.

## 11. Infrastructure checks of the phase 3 gate

Run them after the first apply. The skill function ARN and the link URL are in `tofu output`.

```sh
R=eu-west-1
APP=studyatrium
URL=$(aws lambda get-function-url-config --region "$R" --function-name "voice-bridge-$APP-link" --query FunctionUrl --output text)
```

### (a) An unsigned call to the link URL is refused and never invokes the function

```sh
START=$(date -u +%Y-%m-%dT%H:%M:%SZ)
for i in 1 2 3; do curl -s -o /dev/null -w '%{http_code}\n' "${URL}healthz"; done   # expect 403 three times
```

CloudWatch metrics arrive with a delay of a few minutes. After about ten minutes:

```sh
aws cloudwatch get-metric-statistics --region "$R" --namespace AWS/Lambda \
  --metric-name Invocations --dimensions Name=FunctionName,Value="voice-bridge-$APP-link" \
  --start-time "$START" --end-time "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --period 300 --statistics Sum --query 'Datapoints[].Sum'
```

Expected: an empty list, or only zeros. An empty list is also what a broken metric would show, so run a **positive
control**: one correctly signed call must raise the metric (needs curl 7.75 or newer; the admin identity's temporary
credentials are visible in the process list of this machine for the length of the call):

```sh
eval "$(aws configure export-credentials --format env)"
curl -s -o /dev/null -w '%{http_code}\n' --aws-sigv4 "aws:amz:$R:lambda" \
  --user "$AWS_ACCESS_KEY_ID:$AWS_SECRET_ACCESS_KEY" -H "x-amz-security-token: $AWS_SESSION_TOKEN" "${URL}healthz"
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN
```

With the real package the link function answers an unsigned call it somehow receives with an error, not 403 (a
stub package gives a server error); `Invocations` shows a `Sum` of 1 a few minutes
later. Whether a refused call is also **not billed** cannot be read from a metric; check the next day's bill or treat
it as open.

### (b) The skill function has only the Alexa trigger, with the skill id

```sh
aws lambda get-policy --region "$R" --function-name "voice-bridge-$APP-skill" --query Policy --output text \
  | jq '.Statement[] | {Sid, Principal, Action, Condition}'
aws lambda get-function-url-config --region "$R" --function-name "voice-bridge-$APP-skill"   # expect ResourceNotFoundException
```

Expected: one statement, principal `alexa-appkit.amazon.com`, action `lambda:InvokeFunction`, and a condition on
`lambda:EventSourceToken` equal to the skill id. The URL call fails because the skill function has none.

### (c) No log group exists and the roles deny log writes

```sh
aws logs describe-log-groups --region "$R" --log-group-name-prefix "/aws/lambda/voice-bridge" --query 'logGroups[].logGroupName'
```

Expected: an empty list, also after a signed call and a real skill request.

### (d) The budget alert is unchanged

This project adds no budget. Confirm the sibling's budget still exists:
`aws budgets describe-budgets --account-id "$ACCOUNT_ID" --query 'Budgets[].[BudgetName,BudgetLimit]'`.

### (e) The OIDC trust holds, checked the safe way round

The deploy role's trust pins one exact subject, `repo:OWNER@OWNER_ID/REPO@REPO_ID:environment:production`, and the
plan role's trust another, `...:environment:plan`. Verify both with positive and negative controls, in this order:

1. **Must succeed.** Run **Deploy infra** from `main`. The plan job (environment `plan`, no approval) must assume the
   plan role; then approve the apply job in the `production` environment, which must assume the deploy role. Check
   in each log that `configure-aws-credentials` assumed the role (the log shows the role ARN with the account id
   masked as `***`, no secret). **Check the mask too:** search both job logs (and the plan shown to the reviewer)
   for your account id; it must not appear.
2. **Must be refused.** On a throw-away branch of the repository (not in a fork) add a temporary workflow with
   `permissions: id-token: write` and a job that has **no** `environment:` and only runs
   `aws-actions/configure-aws-credentials` with the deploy role. Run it with `workflow_dispatch`. Expected: the step
   fails with "Not authorized to perform sts:AssumeRoleWithWebIdentity". Repeat with the plan role, and with a
   second environment created without reviewers for each role: all refused. Delete the temporary workflow and
   environment afterwards.
3. **Must be refused (the two roles are separate).** In the same throw-away workflow, run one job in the environment
   `plan` that assumes the **deploy** role and one job in `production` that assumes the **plan** role. Both must be
   refused: the environment decides which role a job gets.
4. **The plan role cannot write.** Optional, with the temporary workflow: in a job in the environment `plan`, after
   assuming the plan role, run `aws s3api put-object --bucket <state_bucket> --key live/probe --body /dev/null`.
   Expected: AccessDenied. Nothing is created.

A typo in the bootstrap variables also refuses, so step 1 matters: a trust refused in step 1 has a wrong value; a
trust accepted in step 2 or 3 would be a real hole and must be fixed first.

The first rotation exercise of the gate is step 4 of section 10.

## What the deploy role can and cannot do

The pipeline role is deliberately boxed in, so that a mistake or a stolen workflow run cannot quietly remove the
guards:

- It cannot change its own role (policy, trust, tags, deletion, boundary) or the GitHub OIDC provider, and cannot
  change or delete the two boundary policies.
- It can create roles and users named `PREFIX-*` only if they carry the boundary policy (`iam:PermissionsBoundary`
  condition on create and on inline-policy changes). The execution boundary allows nothing but the SSM key reads and
  the decrypt through SSM, and denies log writes; the edge boundary allows nothing but the two invoke actions on
  `PREFIX-*` functions. It cannot remove or swap a boundary, and cannot attach managed policies at all.
- It cannot create an access key, read the key parameters, decrypt through SSM, or create or switch a function URL
  to anything but `AWS_IAM` (a request that does not name an auth type is not refused). A resource policy on a function
  may name only the Alexa Skills Kit service or an edge user of this prefix.
- It cannot assume a role of the prefix (`sts:AssumeRole` is denied on `role/voice-bridge-*`), and the execution
  boundary denies reading key parameters (which includes the decrypt through SSM) whenever the credentials do not
  come from a running Lambda function (`lambda:SourceFunctionArn` absent). Lambda sets that key on calls that the
  function code makes from its execution environment, per the
  [Lambda documentation](https://docs.aws.amazon.com/lambda/latest/dg/permissions-source-function-arn.html). A role that
  the deploy role leaves behind, with any trust policy, therefore cannot read keys when someone assumes it directly.
  Only the execution roles carry this boundary: the deploy role and the rotation roles do not, and the rotation role
  keeps its write access. This is checked in the tests, not against AWS: the first real run proves that the functions
  can still read their keys.
- It cannot reach push-relay: its IAM, Lambda, SNS, CloudWatch and SSM scopes are the prefix `voice-bridge-*` in
  `eu-west-1`, and its state bucket is its own. Push-relay's deploy role is scoped to `push-relay-*` in the same way,
  so neither can change the other's roles or users. The test of this side is in
  `infra/modules/aws-app-baseline/tests`; the other side was checked by reading push-relay's baseline policy, not by a
  test here.
- It cannot change a key rotation role, which is created by the bootstrap only.
- It cannot change the plan role (the same mutations are denied on `voice-bridge-plan`), so the guard that proves a
  plan harmless is not editable by the role that applies.

## What the plan role can and cannot do

`voice-bridge-plan` is what the plan job assumes (environment `plan`, no reviewer). It exists so that a job nobody
approves can never change the account, whatever the workflow or the OpenTofu code does.

- **Reads only.** Every Allow is a `Get`, `List` or `Describe` call, on the `voice-bridge-*` functions, roles, users,
  alarms, dashboards and topics in `eu-west-1` (the refresh reads `tofu plan` makes), plus `s3:ListBucket` on the
  state bucket and `s3:GetObject` on `live/*` in it. The bootstrap state (`bootstrap/...`) is not readable. The
  tests pin the exact list of actions and fail on any action that names a write verb.
- **No writes, explicitly.** No `Put`, `Create`, `Delete`, `Update`, `Tag`, `Attach` or `Add`. The state bucket is
  additionally denied `PutObject`, `DeleteObject` and `DeleteObjectVersion`.
- **No `iam:PassRole`** (denied on every resource), **no way to read keys** (`ssm:GetParameter*` denied on the key
  path, `kms:Decrypt` through SSM denied) and **no `sts:AssumeRole`** on any `voice-bridge-*` role.
- **Trust:** the OIDC audience and exactly one subject, `repo:OWNER@OWNER_ID/REPO@REPO_ID:environment:plan`.
  There is no `pull_request` or branch subject on purpose: nothing plans on a pull request (the workflow is
  `workflow_dispatch` only), and a subject that any pull request from a branch of this repository can produce would
  let that branch's workflow read the infrastructure. The `plan` environment is limited to `main`, like `production`.
  If a plan on pull requests is wanted later, that is a new decision: add a second subject to the trust deliberately,
  with its own test.

**The state lock.** The state backend uses the native S3 lock (`use_lockfile`), which is a `PutObject` and a
`DeleteObject` of the object `live/APP/terraform.tfstate.tflock`. The plan role may write no object at all, so the plan
job runs `tofu plan -lock=false`. Allowing writes on the `.tflock` key only was the alternative and was rejected: it
would give a job that nobody approves the power to hold or break the lock of the deploy role (a denial of service), to
save a lock that a plan does not need. `-lock=false` is safe because a plan writes no state; the workflow serialises
deploys per app (`concurrency`, no cancel of a running apply); and the apply job takes the lock itself and refuses a
saved plan whose state changed since it was computed. The worst case of a plan racing a running apply is a plan that
shows a half-applied state; the reviewer reads it, and the apply refuses it if the state moved on.

**What this does not cover.** `lambda:GetFunction` returns a time-limited download link to the function package. The
package is built from this public repository, so it holds nothing secret. The plan job also holds the plan passphrase
and, in its saved plan, every variable value: that is why the plan is encrypted before it is uploaded.

**What this does not stop, and cannot.** Whoever can deploy code can read the keys. The functions are allowed to read
them by design, the pipeline decides which code runs there, and code running in a function can return or send what it
reads, or hand out its own credentials, which carry the source function ARN. The boundary limits which keys a function
could read (its own instance's key types), and the source function ARN deny closes the path through a role that is
assumed from outside; neither tells good code from bad. The real control is the protected `production` environment with
a required reviewer who actually reads the plan and knows what is being deployed. The explicit Deny on reading key
parameters protects against accidental exposure (state, plan output, logs), not against a malicious approved deploy.
