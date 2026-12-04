# voice-bridge

A stateless voice-assistant bridge for self-hosted servers of an app.

A voice assistant such as Amazon Alexa talks to exactly one backend per skill,
and that backend belongs to the publisher of the skill. A self-hosted server of
the app therefore cannot be reached by its users' voice assistant on its own.
This bridge closes the gap: it answers the assistant, lets each user link the
skill to their own server, and forwards each request to that server.

## Design goals

- **Stateless.** No database of users, links or servers. Authorization codes
  and tokens are encrypted, authenticated blobs that only the bridge can open.
- **Nothing kept.** No request logs, no backups, nothing written to disk.
- **One codebase, one instance per app.** Each app runs its own deployed
  instance with its own keys; everything app-specific lives in its own skill
  package and configuration.
- **Vendor neutral.** The core is protocol and linking logic behind ports. The
  runtime, the key source and the assistant platform are adapters.

Every privacy statement about the bridge has a row, with its evidence and its test, in
[docs/privacy-claims.md](docs/privacy-claims.md); a test fails when a row's evidence no longer exists.

## Status

Live since 2026-12-03: the first instance, the Amazon Alexa skill of StudyAtrium,
runs on AWS Lambda behind a Cloudflare Worker (`voice.studyatrium.app`). The core,
the skill, the infrastructure code, the edge Worker and the key rotation tool are in
this repository. The architecture and the account-linking contract are in
[ADR 0001](docs/adr/0001-voice-bridge-architecture-and-contract.md).

## Layout

| Path | Content |
| --- | --- |
| `internal/core` | The domain, no I/O: sealed tokens (`vb1.<type>.<kid>.<b64>`, AES-256-GCM), key rings and kids, PKCE, the server address rules, the link.v1 messages, the profile, locales. `internal/core/alexa` holds the Alexa request and response model and its verification (the assistant's message model is part of the core, ADR 0001 section 2; the adapters only carry it). |
| `internal/ports` | The interfaces the layers meet at: clock, key source, resolver, upstream, and the `Skill` port. |
| `internal/linking` | Account linking: authorize page, address check, callback, token endpoint. |
| `internal/voice` | One skill request: verify, open the access token, run the skill, render. |
| `internal/adapters` | `safehttp` (the guarded client toward users' servers), `httpserver` (link endpoints), `alexa` (event path), `keys` (env, file), `ssmkeys` (Parameter Store), `keyrings`, `awsrotate` (rotation against AWS), `ghactions`, `system`. |
| `internal/architecture` | Tests that guard the layering. |
| `internal/rotation`, `internal/rotationports`, `internal/rotator`, `tools/` | Key rotation: the planner, its ports, the use case, the tool and the checks of its workflow ([docs/rotation-tool.md](docs/rotation-tool.md)). |
| `internal/claimscheck` | Keeps the privacy register ([docs/privacy-claims.md](docs/privacy-claims.md)) in sync with the code. |
| `skills/studyatrium` | The StudyAtrium skill: intents, texts, profile, Alexa skill package. |
| `cmd/studyatrium` | The binary of the StudyAtrium instance; the only place that names a skill. |
| `edge/` | The Cloudflare Worker in front of the link function (routing, abuse limits, SigV4); see [edge/README.md](edge/README.md). |
| `infra/` | OpenTofu: bootstrap, modules and the live configuration of the AWS side; see [infra/README.md](infra/README.md). |
| `docs/`, `contract/` | ADRs, runbooks, the privacy register and the link.v1 contract. |

The core imports the standard library only and knows no app; nothing under
`internal/` imports a skill. `golangci-lint` (depguard) and the architecture
tests enforce it.

## Running locally

Go 1.27 or newer. `go test ./...` runs every test without network access.

The binary reads its configuration from the environment:

| Variable | Meaning |
| --- | --- |
| `VB_FUNCTION` | `skill` (the Alexa event path), `link` (the link endpoints) or `local` (both). |
| `VB_ADDR` | Listen address, default `:8080`. |
| `VB_KEY_SOURCE` | `env` (default), `file` or `ssm` (the deployed functions: Parameter Store, reloaded every five minutes). |
| `VB_KEY_DIR` | Key directory of the `file` source: `<dir>/<type>/<kid>`. |
| `VB_KEY_SSM_PATH` | Parameter path of the `ssm` source, for example `/voice-bridge/<app>`: the keys are `<path>/<type>/<kid>`. It also needs `AWS_REGION`, which the Lambda runtime sets. |
| `VB_KEY_<TYPE>__<KID>` | A key of the `env` source, for example `VB_KEY_TOKEN__k1`. |
| `VB_KEY_TYPES` | Optional; must name the key types of the function. |
| `VB_PROFILE_PATH` | Optional profile file; without it the profile built into the binary is used. |
| `VB_LINK_HOST` | Optional; must equal the profile's link host. |
| `AWS_LWA_PASS_THROUGH_PATH` | Path of the Alexa event, default `/events`. |

Link and token keys are 32 random bytes in standard base64
(`openssl rand -base64 32`). The client secret is 16 to 512 characters of
`[A-Za-z0-9._~-]` only, for example `openssl rand -hex 32`: Alexa sends it in HTTP Basic,
which the token endpoint form-decodes (RFC 6749, section 2.3.1), so `+`, `%` and other
reserved characters would not survive.
The bridge writes no log.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), the [security policy](SECURITY.md) and
the [code of conduct](CODE_OF_CONDUCT.md).

## Licence

The bridge is licensed under [AGPL-3.0-only](LICENSE). Parts meant to be
embedded by other servers are licensed under Apache-2.0; [`REUSE.toml`](REUSE.toml)
states the licence of every file.
