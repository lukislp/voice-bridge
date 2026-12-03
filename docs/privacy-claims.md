# Privacy claims

Every sentence of the privacy text about voice-bridge is a row here (ADR 0001, section 10.2). A row has a claim id,
the plain statement, the scope it holds for, the evidence that makes it true (a file and a symbol in it, or an
infrastructure policy) and how it is tested. A claim with no evidence of any kind is not in the privacy text; if the
documentation says something that nothing backs, it is listed under [Gaps](#gaps) instead.

The claims are limited to what the publisher configures and what this code does. They do not promise what Amazon,
Cloudflare or AWS keep on their side; the privacy text names them as recipients (section "What only the provider can
guarantee").

## How this register is kept in sync

An evidence or test reference is written `` `path::symbol` ``: the file at `path` (from the repository root) must
exist and contain `symbol`. A Go test name must be declared as `func TestName(` in its file. A Terraform test is the
`run` name, a vitest test is a part of its title, a document reference is a phrase of the document.
[`internal/claimscheck`](../internal/claimscheck) reads this file in `go test ./...` (job `test` of CI) and fails when

- a reference points at a file that is gone, or at a symbol that no longer exists in it;
- a claim row has an empty cell, no evidence reference in a code section, or a repeated id;
- a claim the privacy text depends on (the list in `requiredClaims`) is missing;
- the README or ADR 0001 no longer links this file.

The same package also holds two source scans that back claims B1, B2 and B7 (no logging, no file writes, no client
identifying input anywhere in production code) and one test that seals a token and looks for the key and the server
address in it (claim B5). It cannot tell whether a test *proves* its claim; that stays a matter of review.

Scopes: **link** is the Lambda link function (account linking endpoints), **skill** is the Lambda skill function (the
Alexa trigger), both are the same binary `cmd/studyatrium` in two modes. **Worker** is the Cloudflare Worker in
`edge/`. **AWS account** is the infrastructure in `infra/`. **Cloudflare** is the dashboard configuration that no
repository file holds.

## Claims the bridge code makes true

Go tests, in the package of the file named, run with `go test ./...`.

| # | Claim | Scope | Evidence | Tested by |
| --- | --- | --- | --- | --- |
| B1 | The bridge stores nothing about a user, a link or a server: no database, no file, no cache, no backup. Link state, authorization codes, access tokens and refresh tokens are sealed blobs (AES-256-GCM) that only the bridge opens; Amazon holds the tokens. There is no server in which an Amazon token is kept. What a process holds for its life is the profile, its configuration and the cached key rings. | link, skill | `internal/core/token.go::Sealer`, `internal/adapters/keyrings/keyrings.go::keyrings`, `infra/scripts/check-forbidden.sh::dynamodb` | `internal/architecture/architecture_test.go::TestInnerLayersDoNoIO`, `internal/claimscheck/scan_test.go::TestNoProductionCodeLogsPrintsOrWritesAFile`, `internal/core/token_test.go::TestGrantRoundTrip` |
| B2 | The bridge writes no log. The only output of the binary is one line on standard error when it fails to start, naming the mode and the kind of failure and never a key, token or address; the HTTP server's own error log is discarded. | link, skill | `cmd/studyatrium/main.go::io.Discard`, `cmd/studyatrium/main.go::os.Stderr`, `.golangci.yml::the bridge writes no log` | `internal/claimscheck/scan_test.go::TestNoProductionCodeLogsPrintsOrWritesAFile`, `cmd/studyatrium/wire_test.go::TestRunRefusesBadConfiguration`, `cmd/studyatrium/wire_test.go::TestDescribeNamesNoSecrets`, `internal/architecture/architecture_test.go::TestIORulesRefuseViolations` |
| B3 | A server API key, a server address, a token or key material never appears in a printed value, an error or a structured log value: the types that hold them print `[redacted]` with every fmt verb, have no JSON form, and every error is constant text. | link, skill | `internal/core/token.go::Link`, `internal/core/token.go::ErrTokenInvalid`, `internal/core/keyring.go::Format` | `internal/core/token_test.go::TestLinkPrintsNoSecrets`, `internal/core/token_test.go::TestSealerRings`, `internal/adapters/keyrings/keyrings_test.go::TestSourceErrorsNeverCarryKeyBytes`, `internal/adapters/safehttp/safehttp_test.go::TestErrorsNameNothing` |
| B4 | A sealed token holds exactly these members and no others: link state `s` has the assistant's state, the index of its redirect URI, its code challenge, the server origin, the SHA-256 of the browser binding cookie, a nonce and the expiry; code `c` has the server API key, the origin, the user id on the server, the time zone, the challenge, the redirect index, issue time and expiry; access `a` and refresh `r` have the API key, the origin, the user id, the time zone, issue time and expiry. No Amazon user id, device id, name or study data is in a token. Unknown members are refused when a token is opened. | link, skill | `internal/core/token.go::statePayload`, `internal/core/token.go::codePayload`, `internal/core/token.go::grantPayload`, `internal/core/token.go::decodeExact` | `internal/core/token_test.go::TestTokenPayloadIsStrict`, `internal/core/token_test.go::TestVectors`, `internal/core/token_test.go::TestGrantRoundTrip` |
| B5 | Amazon, which stores the access and refresh tokens, sees neither the server API key nor the server address: both are inside the ciphertext. A token opens only in the instance, for the type and with the kid it was sealed for, and not after a change of any of them. | link, skill | `internal/core/token.go::aad`, `internal/core/token.go::seal` | `internal/claimscheck/scan_test.go::TestSealedTokenHoldsNeitherKeyNorOrigin`, `internal/core/token_test.go::TestTokenWrongAAD`, `internal/core/token_test.go::TestTokenRelabelledKIDDoesNotOpen`, `internal/core/token_test.go::TestTokenTamperIsInvalid` |
| B6 | Token lifetimes: link state 10 minutes, authorization code 5 minutes, access token 1 hour, refresh token 365 days. A refresh issues a new access token and a new refresh token (sliding); the old refresh token is not invalidated, because nothing is stored. An expired token does not open. | link, skill | `internal/core/token.go::RefreshLifetime`, `internal/linking/token.go::issue` | `internal/core/token_test.go::TestTokenLifetimes`, `internal/core/token_test.go::TestTokenExpiry`, `internal/linking/token_test.go::TestTokenRefreshWhoAmIOutcomes`, `internal/linking/token_test.go::TestTokenRefreshTokenErrors` |
| B7 | The functions read no client address, no forwarding header, no user agent and no referer. The only request inputs the link function reads are the form and query parameters, `Content-Type`, `Accept-Language`, the client credentials (`Authorization` or `X-VB-Client-Authorization`) and the cookie `__Host-vb_bind`. | link, skill | `internal/adapters/httpserver/server.go::ClientAuthorizationHeader`, `internal/adapters/httpserver/server.go::BindCookieName` | `internal/claimscheck/scan_test.go::TestNoProductionCodeReadsClientIdentifyingInput` |
| B8 | The browser binding protects a linking attempt to the browser that started it: the callback is refused, before any token exchange, when the cookie is missing or differs. The cookie is `__Host-vb_bind`, `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`, 600 seconds, and holds a random value whose SHA-256 is in the sealed state. | link | `internal/linking/callback.go::BrowserBinding`, `internal/adapters/httpserver/server.go::bindCookieMaxAge` | `internal/linking/binding_test.go::TestLinkHijackIsRefused`, `internal/adapters/httpserver/server_test.go::TestBindCookieIsSetWithTheExactAttributes`, `internal/adapters/httpserver/server_test.go::TestBindCookieIsReadAndCleared` |
| B9 | The bridge calls only the server named in a token or typed by the user, and only a public HTTPS address: the address is checked at link time and again at every connection, redirects are not followed, responses are capped. | link, skill | `internal/adapters/safehttp/safehttp.go::DialContext`, `internal/core/address.go::ParseOrigin` | `internal/adapters/safehttp/safehttp_test.go::TestEveryRefusedAddressIsNeverDialed`, `internal/adapters/safehttp/safehttp_test.go::TestDNSRebindingIsCaughtAtConnectTime`, `internal/adapters/safehttp/safehttp_test.go::TestRedirectIsAFailureAndNotFollowed` |
| B10 | The skill function answers only requests of its own skill id: the application id of a request must equal the profile's skill id, and a request that fails any check gets no skill response. | skill | `internal/core/alexa/request.go::applicationId`, `internal/voice/voice.go::New` | `internal/core/alexa/alexa_test.go::TestParseAndVerify`, `internal/voice/voice_test.go::TestRejectedRequests` |
| B11 | When the user's server has voice assistants switched off (`Alexa__Enabled=false`), the bridge refuses to link and says so; for a link that exists, a `401` of the server on a skill request answers with the link card, and a `401` or `403` on a refresh ends the link with `invalid_grant`. | link, skill | `internal/linking/authorize.go::ProblemDisabled`, `skills/studyatrium/env.go::OutcomeLinkRequired` | `internal/linking/authorize_test.go::TestSubmitProbeOutcomes`, `skills/studyatrium/errors_test.go::TestServerFailuresMapToOutcomes`, `internal/voice/voice_test.go::TestOutcomeLinkRequiredEndsTheSessionWithTheLinkCard`, `internal/linking/token_test.go::TestTokenRefreshWhoAmIOutcomes` |

## Claims the edge Worker makes true

Tests are in [`edge/test`](../edge/test) (`pnpm test` in `edge/`, job `test` of the edge workflow).

| # | Claim | Scope | Evidence | Tested by |
| --- | --- | --- | --- | --- |
| E1 | The Worker builds the request to the link function from scratch and drops every header of the client except the ones it is told to pass: `content-type` on the form routes, the client's Basic credentials moved into `x-vb-client-authorization` on the token route, the binding cookie on the callback, and on the routes that render a page (authorize, callback) one normalised language tag, a bare `de` or `en` chosen from the client's `Accept-Language` and never the raw header. No client address, `cf-*` or `x-forwarded-*` header, user agent, referer or raw language header is forwarded. A client-supplied `X-VB-*` header is never copied. | Worker | `edge/src/core/headers.ts::buildUpstreamHeaders`, `edge/src/core/language.ts::normalizeLanguage`, `edge/README.md::Headers: what the function receives` | `edge/test/language.test.ts::forwards the bare tag`, `edge/test/language.test.ts::forwards nothing`, `edge/test/language.test.ts::equal the languages of the link function (texts.go)`, `edge/test/headers.test.ts::forwards only the normalised language tag for a GET page, never the raw header`, `edge/test/headers.test.ts::carries only content-type and the moved credentials, never an identifying header`, `edge/test/headers.test.ts::never copies a client-supplied X-VB header`, `edge/test/headers.test.ts::forwards no header at all for a GET page`, `edge/test/worker.test.ts::sends only the built headers to the function URL` |
| E2 | The only cookie that passes the Worker in either direction is `__Host-vb_bind`: to the function on `GET /oauth/callback` only, and from the function on `POST /oauth/authorize` and `GET /oauth/callback` only, with the exact attributes. Every other cookie and every other `Set-Cookie` is dropped. | Worker | `edge/src/core/headers.ts::bindingCookieHeader`, `edge/src/core/headers.ts::isBindingSetCookie`, `edge/src/core/headers.ts::passedSetCookies` | `edge/test/cookies.test.ts::forwards just the __Host-vb_bind pair and drops every other cookie`, `edge/test/cookies.test.ts::forwards no cookie on any other route`, `edge/test/cookies.test.ts::drops a foreign Set-Cookie of upstream on every route`, `edge/test/cookies.test.ts::drops the binding cookie on routes where it has no business` |
| E3 | Response headers of the function reach the client only from an allow-list; everything else is dropped. | Worker | `edge/src/core/headers.ts::RESPONSE_HEADER_ALLOWLIST` | `edge/test/headers.test.ts::passes the allow-listed headers and drops the rest` |
| E4 | The Worker never hands a raw client address to the rate limiting service. Every limiter key is `HMAC-SHA-256(secret, limiter NUL address)` truncated to 128 bits, with a secret only the Worker holds. Without an address one shared key is used, never an empty or raw one. | Worker | `edge/src/core/limits.ts::ipLimitKey`, `edge/src/adapters/keyed-hash.ts::createKeyHasher` | `edge/test/abuse.test.ts::hands the limiter a keyed hash of the route group and the address, never the address`, `edge/test/abuse.test.ts::uses one shared key when the platform gives no address`, `edge/test/keyed-hash.test.ts::are 128 bits of base64url and contain none of the input`, `edge/test/keyed-hash.test.ts::pins one value` |
| E5 | Without the hash secret the Worker serves nothing: a missing or short `RATE_LIMIT_KEY_SECRET` is a deployment error, and a failing hash or limiter refuses the request instead of falling back to a raw key. | Worker | `edge/src/adapters/env.ts::RATE_LIMIT_KEY_SECRET`, `edge/src/core/handler.ts::createHandler` | `edge/test/worker.test.ts::names a missing or short rate limit secret`, `edge/test/abuse.test.ts::fails closed when the key hash cannot be made`, `edge/test/abuse.test.ts::fails closed when the limiter itself throws` |
| E6 | The only place the Worker reads the client address is the limiter key; no request value goes anywhere else. | Worker | `edge/src/core/limits.ts::ipLimitKey` | `edge/test/architecture.test.ts::never reads a request value into anything but the limiter hash` |
| E7 | The Worker's code stores nothing and writes no log: no storage API, no `console`, no storage, queue, analytics or database binding. | Worker | `edge/check/no-console.mjs::console`, `edge/package.json::check:logs` | `edge/test/architecture.test.ts::uses no storage API and no console`, `edge/test/worker.test.ts::writes nothing to the console on success, refusal or failure paths`, `edge/test/worker.test.ts::declares no storage, queue, analytics or database binding` |
| E8 | The committed wrangler template switches Workers Logs and Logpush off explicitly, names no tail consumer, no `workers.dev` address and no preview URL. The same check runs against the owner's deployed copy before every deploy. | Worker | `edge/wrangler.json::observability`, `edge/check/log-settings.mjs::checkLogSettings`, `.github/workflows/edge.yml::pnpm check:logs` | `edge/test/worker.test.ts::states observability and logpush off instead of relying on defaults`, `edge/test/worker.test.ts::flags every way of switching a log back on`, `edge/test/worker.test.ts::serves only the custom route, never a workers.dev address` |
| E9 | The Worker answers only the five linking routes with their methods; everything else is a 404 or 405 without reaching the function. The WAF rule in the runbook is checked against the same route table. | Worker | `edge/src/core/routes.ts::publicSurface`, `docs/ops/cloudflare-setup.md::voice-bridge allow-list` | `edge/test/routes.test.ts::matches exactly the five paths with the methods of section 6`, `edge/test/waf.test.ts::documents exactly the expression made from routes.ts` |

## Claims about the infrastructure and the deployed configuration

Evidence kinds: **test** (an automated test of the configuration in this repository, `tofu test` or a script of the
infra workflow), **check** (a command the owner runs against the deployed copy, in the runbook named), **review** (read
from the code, no automated test).

| # | Claim | Scope | Evidence | Tested by |
| --- | --- | --- | --- | --- |
| I1 | The execution roles of both functions deny `logs:CreateLogGroup`, `logs:CreateLogStream` and `logs:PutLogEvents`, allow no `logs:*` or wildcard action and have no managed policy attached, so Lambda cannot ship a log line. The permissions boundary denies the same. | AWS account | `infra/modules/aws-lambda-instance/main.tf::DenyLogWrites`, `infra/modules/aws-app-baseline/main.tf::logs:PutLogEvents` | test: `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::execution_roles_deny_log_writes`, `infra/modules/aws-app-baseline/tests/security.tftest.hcl::execution_boundary_has_no_action_outside_the_documented_maximum` |
| I2 | No CloudWatch log group exists for the functions, so there is no log retention to set and no log data to keep. OpenTofu cannot create one, and a group made by hand cannot be written to (I1). | AWS account | `infra/scripts/check-forbidden.sh::aws_(api_gateway`, `docs/ops/aws-setup.md::No log group exists and the roles deny log writes` | test: `infra/scripts/check-forbidden-selftest.sh::aws_cloudwatch_log_group`; check: runbook `docs/ops/aws-setup.md::describe-log-groups` |
| I3 | The AWS side is `eu-west-1` only: the variables, the policies and the Worker's configuration refuse another region. | AWS account, Worker | `infra/bootstrap/variables.tf::eu-west-1 only`, `edge/src/core/config.ts::region must be` | test: `infra/live/studyatrium/tests/second-app.tftest.hcl::the_region_is_eu_west_1_only`, `edge/test/worker.test.ts::signs for eu-west-1 and sends only the built headers to the function URL` |
| I4 | The keys (link, token, client secret) are readable only by code running inside the function of the right kind: the skill function reads the token key only; the link function reads link, token and client secret; neither reads another instance's path; the permissions boundary denies key reads from credentials that do not come from a running function; the deploy role cannot read a key. | AWS account | `infra/modules/aws-lambda-instance/main.tf::ReadOwnKeyTypesOnly`, `infra/modules/aws-app-baseline/main.tf::lambda:SourceFunctionArn` | test: `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::the_skill_function_reads_only_the_token_key`, `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::neither_function_can_read_another_apps_path`, `infra/modules/aws-app-baseline/tests/security.tftest.hcl::execution_boundary_denies_key_reads_outside_a_running_function`, `infra/modules/aws-app-baseline/tests/security.tftest.hcl::deploy_role_cannot_read_key_parameters` |
| I5 | The skill function has no function URL and one entry only: the Alexa Skills Kit trigger for the skill id (`event_source_token`). Only the link function has a function URL, it requires IAM authentication, and only the Worker's IAM user may call it. | AWS account | `infra/modules/aws-lambda-instance/main.tf::AllowAlexaSkillsKitForOneSkill`, `infra/modules/aws-lambda-instance/main.tf::AWS_IAM` | test: `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::the_skill_trigger_is_restricted_to_the_skill_id`, `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::only_the_link_function_has_a_function_url_and_it_requires_iam_auth`, `infra/modules/aws-lambda-instance/tests/security.tftest.hcl::only_the_edge_principal_may_invoke_the_link_function_through_the_url` |
| I6 | The deployed link function URL refuses an unsigned call without invoking the function, and the deployed skill function has only the Alexa trigger with the skill id. | AWS account | `docs/ops/aws-setup.md::An unsigned call to the link URL is refused and never invokes the function` | check: `docs/ops/aws-setup.md::The skill function has only the Alexa trigger, with the skill id` (phase 3 gate, owner, after the first apply) |
| I7 | X-Ray only passes headers through: no `tracing_config` is set, so Lambda stays in PassThrough mode and sends no traces. | AWS account | `infra/modules/aws-lambda-instance/main.tf::AVD-AWS-0066` | review only: no test |
| I8 | Workers Logs, Logpush and tail consumers are off in the deployed Worker. | Cloudflare | `docs/ops/cloudflare-setup.md::Logs, and what Cloudflare keeps anyway`, `edge/check/log-settings-cli.mjs::checkLogSettings` | check: `edge/check/log-settings-cli.mjs::checkLogSettings` run as `node check/log-settings-cli.mjs wrangler.<app>.json` in `edge/` before every deploy, plus the dashboard look of runbook section 7; the template itself is E8 |

## What only the provider can guarantee

These sentences are true as far as the providers document them. Nothing in this repository can prove them, and the
privacy text must not state them as the publisher's own guarantee.

| # | Statement | Scope | Source of truth |
| --- | --- | --- | --- |
| P1 | When a request is blocked by the WAF allow-list rule (runbook `docs/ops/cloudflare-setup.md::WAF custom rule: only the Worker's paths`, section 4), or by the optional zone rate limiting rule (section 5), Cloudflare records the client IP address, path, user agent and country in Security Events and keeps them up to 31 days. The rule exists only in the dashboard, so no test sees it. | Cloudflare | Cloudflare documentation of Security Events; runbook `docs/ops/cloudflare-setup.md::kept up to 31 days`. |
| P2 | Cloudflare keeps the counters of the Rate Limiting binding per location, keyed by the keyed hash of E4, for a time it does not state. A rotation of the hash secret resets them. | Cloudflare | Cloudflare documentation of the binding; runbook section 7. |
| P3 | Cloudflare keeps edge analytics (request counts, status codes) that cannot be switched off. TLS ends at Cloudflare: for the length of a request it handles the Alexa linking parameters, the typed server address, the sealed `state`, the assertion, codes, tokens and the client secret in the Basic header. The Worker does not log or store them. | Cloudflare | Cloudflare; runbook `docs/ops/cloudflare-setup.md::TLS ends at Cloudflare`. |
| P4 | Amazon keeps voice, transcript, intent and slot values (including note text and search terms), the spoken answers and the opaque tokens under its own retention. Amazon never sees the API key or the server address in clear (B5). | Amazon | Amazon; ADR 0001, section 10.1. |
| P5 | AWS keeps function metrics (counts and durations, no content). | AWS account | AWS; dashboard and alarms of `docs/ops/aws-setup.md::Monitoring: dashboard and alarms`. |

## Gaps

Statements in the documentation that nothing in the repository backs, or that the register can only partly back. They
are open work or open decisions, not claims; the privacy text must not state them as fact until closed.

- **G1: no end-to-end capture test.** ADR 0001, section 10.2 plans a capture test over the whole flow (claims 1, 2, 3
  of the outline: nothing reaches a log sink, nothing is written to disk, no per-request state) and a scan of every
  response and `Location` header for a repeated API key, assertion, verifier or server address (outline claims 4 and
  5). None exists yet. B1, B2 and B7 are backed by import and call scans plus unit tests of the redaction, not by a
  run of the whole flow with the output captured. `cmd/studyatrium/e2e_test.go::TestEndToEndLinkingAndSkillRequest`
  runs the flow but asserts none of this.
- **G2: the standard-error startup line.** The README and the ADR say "no log". Strictly, the binary writes one line
  to standard error on a failed start (B2). Lambda cannot ship it (I1), so it reaches no store, but no test pins its
  content except for the two named in B2.
- **G3: the server side of `Alexa__Enabled=false`.** ADR 0001, section 14 says a server with the switch off answers
  `404` for the OAuth client and refuses existing keys with `401`. That is a change in `lukislp/studylife` (phase 2,
  item 10) and not in this repository. B11 covers what the bridge does with those answers, not that the server gives
  them.
- **G4: the optional rate limiting rule.** The runbook (section 5) says the decision to keep the optional Cloudflare
  rate limiting rule "is still open for this project". ADR 0001 records no decision. The Security Events cost of the
  allow-list rule in section 4 is not optional (P1); the second rule would add the same cost. Until it is decided
  either way, the privacy text names Security Events for the allow-list rule only.
- **G5: provider claims without a source in the ADR.** ADR 0001, section 10.1 names no AWS-side record of key reads
  (CloudTrail management events of SSM) and no X-Ray or CloudTrail statement; the sibling register `lukislp/push-relay`
  carries both as review-only claims (I3, I4 there). No CloudTrail trail is created by `infra/`, but whether the
  account has one made elsewhere is a check in the AWS console that nothing here records. I7 is review only.
- **G6: three infrastructure details are unverified against real AWS.** `docs/ops/aws-setup.md` says that the
  `lambda:Principal` condition for the Alexa service principal, the resource ARN IAM evaluates for
  `ssm:GetParametersByPath`, and the `lambda:SourceFunctionArn` condition on key reads (I4) are checked in tests of the
  policy text only, and that the first real run proves them.
- **G7: no automated test of the deployed Worker or the live account.** E8 and I8 hold for the template; the deployed
  copy is only the owner's check (`check:logs` against `wrangler.<app>.json`, the dashboard look). I2, I6 and I8 are
  owner checks of the phase 3 gate, not tests.
- **G8: the SSM key adapter and the rotation tool are not part of this register.** The `ssmkeys` adapter and the
  rotation tool (ADR 0001, sections 4 and 11; phase 3 item 13) are in work elsewhere. Their claims (no key material in
  an error, a function asks only for its own key types, no value in a log) get rows when they merge.
