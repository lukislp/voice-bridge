# Key rotation tool

The tool `tools/rotate` and the workflow `Rotate keys` rotate the **link key** and the **token key** of an
instance (ADR 0001, section 4 and section 11). It copies the design of the rotation tool of
`lukislp/push-relay` (ADR 0002 there, decision Q9 here) and keeps its invariants. The owner steps that let it run
are in [docs/ops/aws-setup.md](ops/aws-setup.md), section 10.

What it does **not** do:

- The Alexa **client secret** stays manual (ADR 0001, section 4): the rotation role has no permission on it.
- The **edge credential** (the access key of the IAM user `voice-bridge-APP-edge` and the Worker secret) is not
  rotated yet. push-relay's tool does it with a Cloudflare API token and a credential fingerprint in the Worker's
  health answer; neither exists in this repository, so that part is a separate change.

The tool lives under `tools/`, not `cmd/`, on purpose: it runs in CI, never in the deployed functions, and it prints
its findings to the job log and writes the job summary by design. `internal/claimscheck` scans `cmd/`, `internal/`
and `skills/` for code that logs, prints or writes a file, because the bridge itself does none of that
([privacy claims](privacy-claims.md), B1 and B2); the tool's output names kids and times only, never a key.

## How a key reaches the functions

```text
Parameter Store                         function (skill or link)
/voice-bridge/<app>/<type>/<kid>  --->  ssmkeys.Source.Keys        one GetParametersByPath per type
                                        keyrings.Cache             caches the rings, reloads them
                                        core.KeyRing               every kid opens, one kid seals
```

- `VB_KEY_SOURCE=ssm`, `VB_KEY_SSM_PATH=/voice-bridge/<app>` and `VB_KEY_TYPES` (the infrastructure sets all three;
  `AWS_REGION` comes from the Lambda runtime).
- The source (`internal/adapters/ssmkeys`) lists every kid of a type with `GetParametersByPath`
  (`WithDecryption`), signed with the execution role's own credentials (SigV4, standard library only, as in
  push-relay: no SDK and no dependency). It validates every parameter and fails as a whole when one is bad: a
  `String` parameter, a kid that the core refuses, a link or token key that is not the standard base64 of exactly 32
  bytes, a client secret that is empty or longer than 16 KiB. A key value is never in an error, a log or a field.
- It keeps nothing between calls. The cache above it (`internal/adapters/keyrings`, unchanged) holds the rings for
  five minutes and reloads them, so **a new kid reaches a warm instance within five minutes**. A reload that fails
  keeps the last good rings and retries after 30 seconds; a cold start always reads fresh.
- There is no "refresh on an unknown kid". It is not needed: a new kid is staged at least two hours (scheduled runs:
  72 hours) before it signs, so every instance has loaded it, and an instance that cannot reload still opens every
  token it could open before. A token with a kid that no instance knows is a token that was never sealed here.

## Which kid seals

`core.SelectKID`, the same rule as for the env and file sources: the highest kid in byte order among those whose
activation time is not after now. A kid `YYYYMMDDHH-n` is active from that full UTC hour, a kid `YYYYMMDD-n` from 00:00
UTC of that day, any other kid at once. The ring evaluates the rule when it seals, not when it loads, so a loaded kid
starts to seal on time even if a later reload fails.

## Rotation rules

| Key type | Cadence | Staged | Retired |
| --- | --- | --- | --- |
| `link` | 90 days | 72 hours before it signs (scheduled), at least 2 hours (manual) | `A(succ) + 1 d` |
| `token` | 90 days | the same | `A(succ) + 372 d` |

`A(succ)` is the activation time of the kid that replaced it. A link state or an authorization code lives minutes. A
refresh token lives 365 days from its last use and is sealed again, with the current kid, at every refresh, so a
token sealed with `k` is dead 365 days after the last request that used it: 365 plus a 7-day margin (instances that
stayed on the old kid, clock skew). With a 90-day cadence a token ring holds five or six kids. The key source reads
at most 50 parameters per type.

The planner (`internal/rotation`) is a pure function of what the run observed and the time. Its invariants, each with
a test:

- it never deletes the current kid, a staged kid or the last active kid;
- it never writes to an existing kid, and never completes a partly written one;
- a new kid sorts above every kid present, so it is the one that signs from its hour on;
- at most one kid is staged at a time;
- the same observation and time give the same plan, and a plan that was carried out is followed by an empty plan.

The bridge runs in one region, so the partial-write cases between regions cannot occur in production. The planner
and the executor keep them (they take a list of regions; the command line takes one) because they are the design
that push-relay proved, and a test of the executor covers the undo of a first copy after a failed second write.

## Running it

```text
rotate run   -app APP [-region eu-west-1] [-dry-run=true|false] [-force none|link|token]
             [-lead-hours 72] [-key-path-prefix /voice-bridge] [-summary-file PATH]
rotate alert -app APP -alarm-topic-arn ARN -run-url URL
```

- **Dry run by default.** `-dry-run` is true unless it is switched off. A dry run is wired with a writer that refuses
  every call, so it cannot change anything even if the flag were mishandled.
- The AWS session comes from `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` only (the
  workflow's OIDC login). The tool reads kid names with `DescribeParameters` (names and types, never a value), writes
  with `PutParameter` and `Overwrite: false`, deletes with `DeleteParameter`. A key is 32 bytes from `crypto/rand`,
  held in memory and in the request body only, and wiped afterwards. After a write the tool lists the names again and
  fails when the new kid is missing. A listing can trail a fresh write by seconds, so a missing kid is looked for up to
  five times, waiting 1, 2, 4 and 8 seconds in between (15 seconds at most); a listing that fails is not retried.
- Exit codes: 0 done, 1 the run failed or raised an alert, 2 usage. An alert (a kid that starts like a date but is
  none, a kid that exists in one region only and activates within the hour, a stage that would not sort above the
  existing kids, no first key set) changes nothing for that key type and fails the run.
- The output names kids and times only. `-summary-file` appends the same lines as Markdown (the workflow passes
  `$GITHUB_STEP_SUMMARY`).

## The workflow

`.github/workflows/rotate-keys.yml`, `workflow_dispatch` and a daily schedule (03:17 UTC):

- A manual run has the inputs `app`, `force`, `dry_run` (default **true**) and `lead_hours` (2 to 720).
- A scheduled run acts only when the repository variable `ROTATION_SCHEDULE_ENABLED` is `true`. It is not set by
  default, so the schedule is inert until the owner switches it on. The apps of a scheduled run come from the
  variable `ROTATION_APPS` (a JSON list).
- The job runs in the environment `rotation-<app>` (deployments from `main` only, no required reviewer) and assumes
  the rotation role from `AWS_ROTATION_ROLE_ARN` through GitHub OIDC. It checks every input and variable before the
  login, so a run that is not set up fails with nothing done.
- One run per app at a time, never cancelled. The runner is hardened with an egress allow-list of the build and the
  three regional AWS endpoints it needs (STS, SSM, SNS).
- A failed acting run publishes a fixed text (the app and the run URL) to the alarm topic, when it exists. The alert
  needs the AWS credentials, so a run that fails before them (the OIDC login, for example a wrong role ARN or a
  broken trust) raises no alert: the only notice is GitHub's own failure mail for the workflow run.
- `tools/rotateworkflow` tests the file: no artifact upload, no shell trace, no `--debug`, no `GITHUB_ENV`, no secret
  reference other than `AWS_ROTATION_ROLE_ARN`, only actions pinned to a commit.

## Where the code is

| Layer | Package | Imports |
| --- | --- | --- |
| Planner (pure) | `internal/rotation` | standard library, `internal/core` |
| Ports | `internal/rotationports` | standard library, `internal/rotation` |
| Application | `internal/rotator` | standard library, `internal/core`, the two above |
| AWS adapter | `internal/adapters/awsrotate` | standard library, the shared signer |
| Output adapter | `internal/adapters/ghactions` | standard library, ports |
| Key source | `internal/adapters/ssmkeys` | standard library, the shared signer |
| Wiring | `tools/rotate`, `cmd/studyatrium` | everything |

The import rules are enforced by `.golangci.yml` (depguard) and `internal/architecture`.
