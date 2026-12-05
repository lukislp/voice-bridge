# edge

Cloudflare Worker in front of the voice-bridge link function: it answers only the account-linking routes,
limits abuse per client address, signs each call to the link function URL (AWS SigV4) and returns the
function's answer. It stores nothing and logs nothing. The runbook is
[docs/ops/cloudflare-setup.md](../docs/ops/cloudflare-setup.md); the design is in
[ADR 0001](../docs/adr/0001-voice-bridge-architecture-and-contract.md), sections 6, 7, 10, 12 and 13.

One Worker serves one app: `voice-bridge-edge-<app>`, on the link host of that app, one region
(`eu-west-1`), one function URL. It is never trusted for authorisation: the link function verifies every
parameter again.

## Layout

```text
src/core        pure: routes, header policy, query target, limits, config, credentials, handler, results;
                imports only sibling core modules, makes no network call
src/adapters    platform: bindings (env.ts), SigV4 signing, upstream fetch, keyed hash, credential fingerprint
src/index.ts    wiring only
check/          the log-settings check and the no-console check (check:logs)
wrangler.json   template with placeholder values; the real file is edge/wrangler.<app>.json (gitignored)
```

## Routes

Everything else is a 404 without a body, answered by the Worker; a known path with another method is a 405
with `Allow`. Methods follow ADR section 6.

| Route | Method | Counted by | Body cap | Query forwarded | Deadline |
| --- | --- | --- | --- | --- | --- |
| `/oauth/authorize` | `GET` | `RL_AUTHORIZE` per IP | none | yes (rebuilt, see below) | `upstream_timeout_ms` |
| `/oauth/authorize` | `POST` | `RL_AUTHORIZE` per IP | 8 KiB | no | `upstream_timeout_ms` (same-origin posts only, see below) |
| `/oauth/callback` | `GET` | `RL_CALLBACK` per IP | none | yes (rebuilt) | `upstream_timeout_ms` |
| `/oauth/token` | `POST` | `RL_TOKEN` per IP | 4 KiB | no | at most 4.3 s |
| `/static/<name>` (up to 3 plain segments) | `GET` | `RL_STATIC` per IP | none | no | `upstream_timeout_ms` |
| `/healthz` | `GET` | `RL_HEALTH` per IP | none | no | `upstream_timeout_ms` |

## Rate limits and the WAF rule

Every route is counted per client by a Workers Rate Limiting binding. A client is an IPv4 address or,
for IPv6, its /64 prefix (`src/core/client-address.ts`); an IPv4-mapped IPv6 address counts as the IPv4
address it carries. The limits are written once in `src/core/limits.ts` (`LIMIT_POLICY`); `wrangler.json`
declares the same numbers and a test fails if the two differ.

| Limiter | Routes | Limit |
| --- | --- | --- |
| `authorize` (`RL_AUTHORIZE`) | `GET` and `POST /oauth/authorize`, one shared budget | 10 a minute per IP |
| `token` (`RL_TOKEN`) | `POST /oauth/token` | 60 a minute per IP |
| `health` (`RL_HEALTH`) | `GET /healthz` | 30 a minute per IP |
| `callback` (`RL_CALLBACK`) | `GET /oauth/callback` | 10 a minute per IP |
| `static` (`RL_STATIC`) | `GET /static/*` | 60 a minute per IP |

An empty bucket is a 429 with `Retry-After: 60` (the token route answers JSON `temporarily_unavailable`); a
limiter that cannot answer is a 503. The callback has its own budget so it does not eat the authorize one (one
callback per linking attempt), and static assets are cheap but unbounded without one. The binding counts per
Cloudflare location and is eventually consistent, so the limit is approximate.

The Cloudflare WAF custom rule that blocks every path and method outside the table above is set by the owner in
the dashboard. Its expression is in [the runbook](../docs/ops/cloudflare-setup.md) section 4, and
`test/waf.test.ts` fails when it no longer matches `src/core/routes.ts` (`publicSurface()`, `src/core/waf.ts`).

- `POST /oauth/authorize` (the address form) must come from the link page itself, or the Worker answers 403 (plain
  text, no cookie, the function is not called). A browser sends `Origin` on every POST, so a present `Origin` must be
  exactly the origin the request arrived at (`https://<link host>`); only without an `Origin` does
  `Sec-Fetch-Site: same-origin` count. `null`, another host, another scheme or port, and a request with neither header
  are refused. This stops a foreign page from auto-submitting an attacker's Alexa state with a victim's server
  address, which would set the browser-binding cookie in the victim's browser. The function checks the same rule
  again (`internal/core/origin.go`), so a request that skipped the Worker is refused there as well.
- POST bodies must be `application/x-www-form-urlencoded` (optionally `charset=utf-8`); anything else is 415.
  The size is checked by declared length and again while reading, before the function is called.
- The query string of the authorize page and the callback is rebuilt pair by pair in the received order, each
  name and value percent-encoded the way SigV4 encodes it, so the signed and the sent form cannot differ. The
  Worker does not look at the values. More than 8192 characters is 414.
- The token route answers 503 itself when the function does not answer within 4.3 s (Amazon allows 4.5 s). There
  is no second attempt for any route: the Worker cannot know whether the function already ran.
- A platform answer of the function URL (a refused signature, a throttle: it carries `x-amzn-errortype`) and
  any answer, of any status, without the marker `X-VB-Origin: link` become the Worker's own 503, so no AWS text
  reaches a browser. The token route then answers JSON `{"error":"temporarily_unavailable"}`; other routes a
  short plain text.
- The link function sets `X-VB-Origin: link` on every answer it writes itself. Such an answer passes through
  with its own status, even `502`/`503`/`504`: the address page with an error hint, the callback error page
  and the "assistants are turned off" page are deliberate and tell the user what to do. The marker is a
  signal only (not on the allow-list, never forwarded), and the platform cannot add it to its own errors.
- Redirects of the function (the `303` to the user's server, the `302` to Alexa) are returned as they are.
- Response headers are passed by allow-list: `content-type`, `cache-control`, `pragma`, `location`, `retry-after`,
  `www-authenticate`, `content-security-policy`, `referrer-policy`, `x-content-type-options`, `x-frame-options`,
  `permissions-policy`, `content-language`, plus the binding `Set-Cookie` described below.
  Without a `cache-control` from the function, everything but `/static/*` gets `no-store`.
- Every answer of the Worker, its own refusals and the function's pages alike, carries
  `Strict-Transport-Security: max-age=31536000` (no `includeSubDomains`, no `preload`). The Worker sets it itself
  and ignores any value from the function; the link pages are the only HTML, so this is the one place it belongs.

## Headers: what the function receives

The Worker builds the request headers from scratch. Nothing is copied from the client by name, so a new
identifying header of a proxy or of Cloudflare is dropped by default.

| Header sent to the function | When |
| --- | --- |
| `content-type: application/x-www-form-urlencoded` | POST routes (normalised: a `charset=utf-8` suffix is dropped) |
| `x-vb-client-authorization: <value>` | `POST /oauth/token`, when the client sent `Authorization: Basic ...` |
| `cookie: __Host-vb_bind=<value>` | `GET /oauth/callback` only, when the incoming `Cookie` holds exactly one valid binding cookie (see below) |
| `accept-language: <tag>` | `GET`/`POST /oauth/authorize` and `GET /oauth/callback` (the routes that render a page), only when the client's `Accept-Language` matches a supported language; `<tag>` is a bare `de` or `en`, never the raw header (see below) |
| `origin: https://<link host>` | `POST /oauth/authorize` only, and only when the client's `Origin` is exactly the origin the request arrived at (the Worker never forwards the client's own string, and a different `Origin` is a 403) |
| `sec-fetch-site: same-origin` | `POST /oauth/authorize` only, and only when the client sent exactly `same-origin` (any other value is not forwarded) |
| `host`, `x-amz-date`, `x-amz-content-sha256`, `authorization` (the SigV4 signature) | always, set by the signer |

No client address, `cf-*` header, `x-forwarded-*`, user agent, other cookie or referer is forwarded, and the raw
`Accept-Language` never is. The function does not see the client IP; the only place an address is read is the
limiter key (below).

The link function picks the language of its pages from `Accept-Language`, and the Worker builds its headers from
scratch, so it passes the language on in normalised form (`src/core/language.ts`): the header is parsed
(q-values, case-insensitive, region subtags such as `de-AT` count as `de`, `*` and malformed entries are ignored,
a value over 256 characters is ignored), the best match among the supported languages is chosen, and only that bare
tag is sent. When nothing matches, no header is sent and the function uses its default (English). The supported
languages are `de` and `en`; the source of truth is `language` in `internal/adapters/httpserver/texts.go`, and
`test/language.test.ts` reads that file and fails when the list in the Worker drifts from it.

### Contract point with the link function: `X-VB-Client-Authorization`

Alexa sends the client secret of the skill in the HTTP `Authorization: Basic` header of `POST /oauth/token`
(ADR 0001 section 6.7 and 10.1, `alexa.client_auth = basic`). The function URL needs the same header for the
SigV4 signature. The ADR and the infra change name no header for this, so this change proposes one:

- The Worker moves the client's value (only the `Basic <base64>` form, at most 2048 characters) into
  `X-VB-Client-Authorization` and signs the call with the real `Authorization` header. A client's own
  `Authorization` on any other route is dropped.
- The Worker never copies a client-supplied `X-VB-*` header. A client can therefore not spoof the moved header,
  and it is the function URL's IAM auth (only the Worker's IAM user may call it) that makes the value
  trustworthy to the function.
- The function must read the client credentials of the token endpoint from `X-VB-Client-Authorization`,
  not from `Authorization` (which carries the signature). With `alexa.client_auth = body` nothing changes:
  the credentials stay in the form body.
- Without an `Authorization: Basic` header the function simply receives no such header and decides what an
  absent credential means (`invalid_client`).

### Contract point: the browser-binding cookie `__Host-vb_bind`

The link function binds a linking attempt to the browser that started it (protection against link hijacking).
It sets the cookie on `POST /oauth/authorize` and reads and clears it on `GET /oauth/callback`. The Worker passes
exactly this one cookie, nothing else, in both directions:

- **Response, on `POST /oauth/authorize` and `GET /oauth/callback` only:** a `Set-Cookie` is passed only if its
  name is exactly `__Host-vb_bind`, its value is empty or 1 to 64 base64url characters, and its attributes are
  `Secure`, `HttpOnly`, `SameSite=Lax` and `Path=/`, optionally `Max-Age` (digits) and `Expires`. A `Domain`, any
  other `SameSite` or `Path`, a missing required attribute or any unknown attribute (for example `Partitioned`)
  drops the cookie. The clearing cookie of the callback (`Max-Age=0`, empty value) passes. Every other
  `Set-Cookie`, and any `Set-Cookie` on another route, is dropped. The Worker reads the cookies with
  `getSetCookie()`, one by one, because `Headers.get` would merge them.
- **Request, on `GET /oauth/callback` only:** the function receives a `Cookie` header that holds only
  `__Host-vb_bind=<value>`, parsed from the incoming `Cookie`; all other cookies are dropped. A value over 64
  characters or outside base64url, an empty value, or a repeated binding cookie is dropped (no `Cookie` header at
  all). On every other route no cookie is forwarded. The header is part of the SigV4 signature (the signer signs
  every header it sends); a test checks `cookie` is in `SignedHeaders`.

## Secrets

Set with `wrangler secret put <NAME> -c wrangler.<app>.json` (the value is prompted, never put on a command
line):

| Name | Purpose | If missing or wrong |
| --- | --- | --- |
| `AWS_CREDENTIALS` | Signs the calls to the link function URL: one JSON value `{"access_key_id": "...", "secret_access_key": "..."}` of the IAM user `voice-bridge-<app>-edge`. | The Worker throws a `ConfigError` (`secret AWS_CREDENTIALS is missing` or `is malformed`, never the value) and serves nothing (fail closed). |
| `RATE_LIMIT_KEY_SECRET` | Key of the HMAC-SHA-256 that turns a client IP into the opaque key of the Rate Limiting binding (at least 32 characters). | `ConfigError` naming the secret; nothing is served. It never falls back to raw keys. |

The legacy names `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` are **refused**: this
Worker is new and has no legacy pair, so a leftover one is a deployment error, not something to ignore.
Rotating `RATE_LIMIT_KEY_SECRET` only resets the counters.

## Configuration

`vars.APP_CONFIG` in the deployed copy of `wrangler.json`:

| Field | Meaning |
| --- | --- |
| `app_id` | Lower-case id of the app (`a-z`, `0-9`, `-`). Only checked for shape. |
| `region` | Must be `eu-west-1`. |
| `link_origin` | The function URL origin, `https://<id>.lambda-url.eu-west-1.on.aws` (OpenTofu output `link_function_url`, without the trailing slash). Any other host is refused, so a signature never goes elsewhere. |
| `upstream_timeout_ms` | Optional, 1000 to 25000, default 10000. The token route is additionally capped at 4300. The link function's own timeout is 10 s and it answers its pages within 8.5 s (`timeouts.link_budget_ms` in the profile), so keep this at 10000 or more: the Worker must not give up before the function has answered. |

The rate limit counts are in `ratelimits` and must match `LIMIT_POLICY` (see Rate limits above). `limit_periods`
is gone from `APP_CONFIG`: the windows now come from `LIMIT_POLICY`; a leftover `limit_periods` is ignored.

## `/healthz` and the credential fingerprint

`GET /healthz` calls the function's own `/healthz` (signed) and answers
`{"status": "ok" | "down", "credential": "<8 characters>", "regions": {"eu-west-1": "ok" | "unavailable"}}`
with 200 or 503. `credential` is the first 8 characters of `base64url(SHA-256(access key id))` (no padding) of
the key the Worker signs with, so a key rotation can see which key is in use. An access key id is an identifier,
not a secret, and the hash cannot be reversed; the secret access key never enters it.

## Logs stay off

`wrangler.json` sets `observability` to `{ "enabled": false }` and `logpush` to `false`, and has no
`tail_consumers`. The code never calls the console, and declares no storage, queue or analytics binding.
`pnpm run check:logs` checks the template and that `src/` does not use the console; for the deployed copy,
which is not in this repository, run the first half by hand before every deploy:

```text
node check/log-settings-cli.mjs wrangler.<app>.json
```

## Development

```text
pnpm install --frozen-lockfile
pnpm run typecheck
pnpm run lint
pnpm run check:logs
pnpm test
pnpm run build:dry
```

The tests run in the Workers runtime (`@cloudflare/vitest-plugin`); the dry run bundles the Worker and uploads
nothing. On Windows, `workerd` fails to start from a path longer than the 260 characters of the Win32 limit;
use a short checkout path.
