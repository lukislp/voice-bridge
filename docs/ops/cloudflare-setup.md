# Cloudflare setup of the edge Worker (owner)

Runbook for the owner. It covers one app; a second app repeats it with its own values (last section). Nothing here
is automated by this repository: the Worker is deployed by hand and no deploy workflow exists. The code is in
`edge/` (see its README); the design is in ADR 0001 sections 6, 7, 10, 12 and 13. The AWS side (function URL,
the IAM user of the Worker, its access key) is in `docs/ops/aws-setup.md`, sections 9 and 11, which comes with the
infrastructure change; do that first.

What the Worker is and is not: the public entry of the link host. It answers only `/oauth/authorize`,
`/oauth/callback`, `/oauth/token`, `/static/*` and `/healthz`, limits abuse per client address, signs each call to
the link function URL and returns the answer. It is never trusted for authorisation. Its code stores nothing (no
KV, Durable Object, D1, R2, Analytics Engine, Queue) and writes no log, and its configuration switches Workers
Logs, Logpush and tail consumers off. Cloudflare itself keeps what the code cannot prevent (section 7).

## 0. What you need

- A Cloudflare account on the Free plan and the zone of the link host (decision Q1: `voice.studyatrium.app`).
- The link function URL from the infrastructure outputs (`tofu output link_function_url`), the region
  `eu-west-1`, and the access key of the IAM user `voice-bridge-<app>-edge` (`docs/ops/aws-setup.md`, section 9).
- Node 24 and pnpm (`edge/.node-version`, `packageManager` in `edge/package.json`), and `wrangler login` on the
  machine that deploys.
- Amazon requires the link host on port 443 with a publicly trusted certificate: a proxied Cloudflare record
  and Cloudflare's universal certificate satisfy both.

## 1. The per-app configuration file

The repository holds `edge/wrangler.json` as a template with placeholder values (`example-app`, a made-up
function URL). It must stay a template: no real origin, account id or key is committed. Make the real
configuration next to it and keep it out of the repository (it is git-ignored as `wrangler.*.json`):

```text
cp edge/wrangler.json edge/wrangler.<app>.json
```

Change these fields and nothing else:

| Field | Value |
| --- | --- |
| `name` | `voice-bridge-edge-<app>`, unique in the account. |
| `vars.APP_CONFIG.app_id` | The app id (`a-z`, `0-9`, `-`). |
| `vars.APP_CONFIG.link_origin` | `https://<id>.lambda-url.eu-west-1.on.aws`, the function URL without the trailing slash. |
| `ratelimits[*].namespace_id` | Five positive integers, unique per limiter in the account. The template uses 2001 to 2005; push-relay in the same account uses 1001 to 1004. Use another set for each app. |
| `ratelimits[*].simple` | Leave `limit` and `period` as the template has them. They are the approved limits (section 5) and `edge/src/core/limits.ts` (`LIMIT_POLICY`) holds the same numbers; a test fails if the file and the code differ, and the `Retry-After` of a 429 is the window from there. |
| `routes` | Add `"routes": [{ "pattern": "voice.studyatrium.app/*", "zone_name": "studyatrium.app" }]`. |

`workers_dev` and `preview_urls` stay `false`, `observability` stays exactly `{ "enabled": false }`, `logpush`
stays `false` and no `tail_consumers` is added. Check your copy and that it bundles:

```text
cd edge
pnpm install --frozen-lockfile
node check/log-settings-cli.mjs wrangler.<app>.json
pnpm exec wrangler deploy --dry-run -c wrangler.<app>.json
```

The Worker validates its configuration on the first request of every isolate. A wrong value does not half-work:
the request fails with an error that names every problem (visible in the dashboard's error list and in
`wrangler tail`; it contains no request data and no secret).

## 2. The route and the failure mode

1. DNS: in the zone, create `voice` as a proxied (orange cloud) record. The target is never used because the Worker
   answers every request; use a placeholder such as `AAAA 100::`.
2. Deploy once: `pnpm exec wrangler deploy -c wrangler.<app>.json`. This attaches the route from the configuration.
3. Set the route to **fail closed**: dashboard, Workers & Pages, the Worker, Settings, Domains & Routes, the route,
   Failure mode, "Fail closed".

Why: on the Free plan the Worker has 100,000 requests a day. Over the limit, Cloudflare returns error 1027 with
"fail closed", or with "fail open" skips the Worker and sends the request to the origin. There is no origin
worth reaching and the abuse limits live in the Worker, so a request must never bypass it. Alexa then sees an error
for that moment, which ADR 0001 section 13 treats like any other outage of the link host.

## 3. Secrets without shell history

```text
pnpm exec wrangler secret put AWS_CREDENTIALS -c wrangler.<app>.json
pnpm exec wrangler secret put RATE_LIMIT_KEY_SECRET -c wrangler.<app>.json
```

Wrangler prompts for the value and does not echo it. Never put a value on a command line or in a pipe from
`echo`: both land in shell history or process lists.

| Secret | Value |
| --- | --- |
| `AWS_CREDENTIALS` | One JSON object with exactly the members `access_key_id` and `secret_access_key` (id of 16 to 128 characters of `A-Z0-9`, secret of at least 16 characters). Hand a freshly created key straight over as `docs/ops/aws-setup.md` section 9 shows. |
| `RATE_LIMIT_KEY_SECRET` | At least 32 random characters, for example 32 random bytes as base64, from your password manager. One per app; never reused. |

- A missing or malformed secret, a missing rate limiting binding or a bad `APP_CONFIG` makes the first request of
  the isolate throw a `ConfigError` that names the problem (never a value), and nothing is served: fail closed.
- The legacy secrets `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` are refused outright.
  This Worker has no legacy pair to migrate from.
- Rotating `RATE_LIMIT_KEY_SECRET` only resets the counters: every key changes, so each bucket starts empty for one
  window. Nothing else depends on it. Set it before the first deploy, or the Worker fails closed until you do.
- Rotating the AWS credential (ADR 0001 section 11 plans an automated rotation): create the second access key of
  the IAM user, `wrangler secret put AWS_CREDENTIALS` with the new pair, check `/healthz` shows the new
  `credential` fingerprint, then delete the old key in AWS.
- Check the names, not the values: `pnpm exec wrangler secret list -c wrangler.<app>.json`.

The fingerprint is the first 8 characters of `base64url(SHA-256(access key id))`. To compute the expected one for
a key id (the id is public, not a secret):

```text
printf %s "AKIA..." | openssl dgst -sha256 -binary | basenc --base64url | cut -c1-8
```

## 4. WAF custom rule: only the Worker's paths (owner step)

The Worker already answers 404 and 405 for everything else, but a request that Cloudflare blocks first never
costs a Worker invocation (100,000 a day on the Free plan, section 2). The rule is set in the dashboard by the
owner; this repository never changes Cloudflare. Create it once per link host:

1. Dashboard, the zone, Security, Security rules, Create rule, Custom rules.
2. Rule name: `voice-bridge allow-list`.
3. Choose "Edit expression" and paste the expression below, with the host replaced by your link host if it is not
   `voice.studyatrium.app`.
4. Action: **Block**. Leave the response as the default.
5. Place the rule first (or deploy it as the only custom rule) and Deploy.

<!-- waf-expression:begin -->
```text
http.host eq "voice.studyatrium.app" and not (
  (http.request.uri.path eq "/oauth/authorize" and http.request.method in {"GET" "POST"})
  or (http.request.uri.path eq "/oauth/callback" and http.request.method eq "GET")
  or (http.request.uri.path eq "/oauth/token" and http.request.method eq "POST")
  or (http.request.uri.path eq "/healthz" and http.request.method eq "GET")
  or (starts_with(http.request.uri.path, "/static/") and http.request.method eq "GET")
)
```
<!-- waf-expression:end -->

The rule reads: for this host, block every request that is not one of these path and method pairs. The list is
derived from the Worker's route table (`edge/src/core/routes.ts`):

<!-- waf-surface:begin -->
- `GET, POST /oauth/authorize`
- `GET /oauth/callback`
- `POST /oauth/token`
- `GET /healthz`
- `GET /static/*`
<!-- waf-surface:end -->

Notes:

- Both blocks above are checked by `edge/test/waf.test.ts`: the build fails if a route is added, removed or given
  another method in `routes.ts` without this section being updated. Update the rule in the dashboard at the same time.
- `/static/` is allowed as a prefix; the Worker narrows it to one to three plain segments and answers 404 for the rest.
- `HEAD` and `OPTIONS` are blocked as well (the Worker would answer 405). The path match is exact and
  case-sensitive, so `/oauth/token/` is blocked, as it would be a 404.
- A blocked request gets Cloudflare's 403 page. Cloudflare records the client IP, path, user agent and country in
  Security Events (kept up to 31 days); the privacy text must name it, as for the rule of section 5.

## 5. Rate limits, and a Cloudflare rate limiting rule as a second layer (optional)

The Worker counts every route per client address with the Workers Rate Limiting binding. Counters are keyed by a
keyed hash of the limiter name and the counting unit of the address (the IPv4 address or the IPv6 /64 prefix, from the
release that includes #39; earlier releases use the full address), never a raw address. The approved limits, which are
the template in `edge/wrangler.json` and `LIMIT_POLICY` in `edge/src/core/limits.ts`:

| Route | Limiter (binding) | Limit |
| --- | --- | --- |
| `GET` and `POST /oauth/authorize` (together) | `authorize` (`RL_AUTHORIZE`) | 10 a minute per IP |
| `POST /oauth/token` | `token` (`RL_TOKEN`) | 60 a minute per IP |
| `GET /healthz` | `health` (`RL_HEALTH`) | 30 a minute per IP |
| `GET /oauth/callback` | `callback` (`RL_CALLBACK`) | 10 a minute per IP (own budget, one call per linking attempt) |
| `GET /static/*` | `static` (`RL_STATIC`) | 60 a minute per IP (stylesheet, fonts, icon of a visit) |

An exhausted limit is answered with 429 and `Retry-After: 60`. If the limiter cannot answer, the request is refused
with 503 (fail closed).

Known limitation of the binding, which is why a second layer can be worth having: a counter exists per Cloudflare
location and is eventually consistent, so the limit is approximate, and one address reaching several locations has
a budget in each. The binding also supports only windows of 10 or 60 seconds. A zone rate limiting rule is a coarse
second layer that runs before the Worker. The Free plan allows
one rule, counted per IP, with a 10 second window and a 10 second block (Security, WAF, Rate limiting rules):

- When: `http.host eq "voice.studyatrium.app"`
- Characteristic: IP
- Requests: a flood guard well above any legitimate use of one address, for example 100 in 10 seconds
  (this number is a proposal).
- Action: Block, for 10 seconds

Cloudflare records the client IP, path, user agent and country for a blocked request in Security Events, kept up
to 31 days. That is the cost of this layer, and the privacy text must name it if the rule is kept (push-relay made
the same decision; it is still open for this project, ADR 0001 section 10).

## 6. Checking a deployment

After every deploy:

1. `curl -s https://voice.studyatrium.app/healthz` shows `"status":"ok"`, `"regions":{"eu-west-1":"ok"}` and a
   `credential` equal to the fingerprint of the key you set.
2. With the WAF rule of section 4 in place, `curl -s -o /dev/null -w '%{http_code}\n' https://voice.studyatrium.app/nope`
   is 403 (Cloudflare's block page, the Worker is not reached), and the same for a `GET` of
   `https://voice.studyatrium.app/oauth/token`. A `POST` to `/oauth/token` without a body is the Worker's own 415.
   Without the rule the two answers are 404 and 405.
3. The first real linking exercises `/oauth/authorize`, `/oauth/callback` and `/oauth/token` (ADR 0001 section 18,
   phase 4). If the function URL is unreachable or answers with a platform error, the Worker turns it into 503.
4. Repeat the log check of section 7 once; a deployment from an old copy of the configuration can switch a log
   setting back on.

## 7. Logs, and what Cloudflare keeps anyway

The configuration sets `observability.enabled` to `false` and `logpush` to `false` and declares no tail consumer.
The code never calls the console. Tests pin this for the committed template, but the deployed file is git-ignored,
so check it with the same function the tests use, after every edit and before every deploy:

```text
cd edge
node check/log-settings-cli.mjs wrangler.<app>.json
```

It prints `OK` or one `FAIL` line per problem and exits non-zero on a problem. The dashboard still has the last
word: Workers & Pages, the Worker, Observability shows Workers Logs as disabled; Account Home, Analytics & Logs,
Logpush has no job for this Worker; Settings shows no tail consumer. `wrangler tail` streams exceptions live and
stores nothing; use it only while debugging.

What Cloudflare keeps that this configuration cannot switch off, and the privacy text must say (ADR 0001
section 10, claims E1 to E3):

- Edge analytics (request counts, status codes).
- The counters of the Rate Limiting binding, keyed by a keyed hash, per location, for a time Cloudflare does not
  state. Cloudflare never receives a raw address from the Worker.
- Security Events of the WAF custom rule (section 4) and of the optional rate limiting rule (section 5).
- TLS ends at Cloudflare: for the duration of a request it handles the Alexa linking parameters, the typed server
  address, the sealed `state`, the assertion on the callback, codes, tokens and the client secret in the Basic
  header. The Worker does not log or store them.
- Network Error Logging (NEL). It is a feature of the zone, not of the Worker: Cloudflare adds `Report-To` and `NEL`
  response headers (reporting endpoint `a.nel.cloudflare.com`), seen on `voice.studyatrium.app`. A browser that
  supports NEL then reports a failed request at network level (DNS, TCP, TLS, a dropped connection) to Cloudflare.
  By the NEL specification such a report holds the URL of the failed request, including its query string, the server
  address, protocol, method, error type and timing; Cloudflare also sees the sender's IP address and user agent. On
  the callback the query holds the sealed `state` and the one-time assertion. The exact content of Cloudflare's
  reports is not documented by Cloudflare and is not verified here. The owner can switch it off for the zone in the
  dashboard (Network, Network Error Logging); the header then disappears. Check the response headers of
  `/healthz` after the change.

## 8. Alerting

The Free plan stops serving at 100,000 requests a day (reset at midnight UTC). Monitor
`https://voice.studyatrium.app/healthz` from the status page: it answers 200 with `ok`, and 503 when the link
function cannot be reached or refuses the signature. If the account offers a Workers usage notification on the
Free plan, enable it (Notifications, Add).

## 9. A second app

The code never changes. For the next app: its own zone or subdomain and DNS record (section 2), a copy of the
template with `name`, `app_id`, that app's `link_origin` and five new `namespace_id` values (section 1), its own WAF
rule with that host (section 4), its own
IAM user and secrets (section 3; never share a credential between apps), deploy with `-c wrangler.<app2>.json`,
set fail closed. The tests assert that no source file knows an app by name or branches on an app id.
