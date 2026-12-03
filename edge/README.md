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
| `/oauth/authorize` | `GET` | none | none | yes (rebuilt, see below) | `upstream_timeout_ms` |
| `/oauth/authorize` | `POST` | `RL_AUTHORIZE` per IP | 8 KiB | no | `upstream_timeout_ms` |
| `/oauth/callback` | `GET` | none | none | yes (rebuilt) | `upstream_timeout_ms` |
| `/oauth/token` | `POST` | `RL_TOKEN` per IP | 4 KiB | no | at most 4.3 s |
| `/static/<name>` (up to 3 plain segments) | `GET` | none | none | no | `upstream_timeout_ms` |
| `/healthz` | `GET` | `RL_HEALTH` per IP | none | no | `upstream_timeout_ms` |

- POST bodies must be `application/x-www-form-urlencoded` (optionally `charset=utf-8`); anything else is 415.
  The size is checked by declared length and again while reading, before the function is called.
- The query string of the authorize page and the callback is rebuilt pair by pair in the received order, each
  name and value percent-encoded the way SigV4 encodes it, so the signed and the sent form cannot differ. The
  Worker does not look at the values. More than 8192 characters is 414.
- The token route answers 503 itself when the function does not answer within 4.3 s (Amazon allows 4.5 s). There
  is no second attempt for any route: the Worker cannot know whether the function already ran.
- A platform answer of the function URL (a refused signature, a throttle: it carries `x-amzn-errortype`) and a
  `502`, `503` or `504` from the function become the Worker's own 503, so no AWS text reaches a browser. The
  token route then answers JSON `{"error":"temporarily_unavailable"}`; other routes a short plain text.
- Redirects of the function (the `303` to the user's server, the `302` to Alexa) are returned as they are.
- Response headers are passed by allow-list: `content-type`, `cache-control`, `pragma`, `location`, `retry-after`,
  `www-authenticate`, `content-security-policy`, `referrer-policy`, `x-content-type-options`, `x-frame-options`,
  `permissions-policy`, `content-language`, plus the binding `Set-Cookie` described below. Without a `cache-control` from the function, everything but
  `/static/*` gets `no-store`.

## Headers: what the function receives

The Worker builds the request headers from scratch. Nothing is copied from the client by name, so a new
identifying header of a proxy or of Cloudflare is dropped by default.

| Header sent to the function | When |
| --- | --- |
| `content-type: application/x-www-form-urlencoded` | POST routes (normalised: a `charset=utf-8` suffix is dropped) |
| `x-vb-client-authorization: <value>` | `POST /oauth/token`, when the client sent `Authorization: Basic ...` |
| `cookie: __Host-vb_bind=<value>` | `GET /oauth/callback` only, when the incoming `Cookie` holds exactly one valid binding cookie (see below) |
| `host`, `x-amz-date`, `x-amz-content-sha256`, `authorization` (the SigV4 signature) | always, set by the signer |

No client address, `cf-*` header, `x-forwarded-*`, user agent, other cookie, referer or language is forwarded. The
function does not see the client IP; the only place an address is read is the limiter key (below).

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
| `limit_periods` | Window in seconds (10 or 60) of `authorize`, `token` and `health`. Must equal the `period` of the matching `ratelimits` entry (a test pins the template). |
| `upstream_timeout_ms` | Optional, 1000 to 25000, default 10000. The token route is additionally capped at 4300. |

The rate limit counts are in `ratelimits` (`RL_AUTHORIZE` 10 a minute, `RL_TOKEN` 60 a minute, `RL_HEALTH` 30 a
minute per Cloudflare location and address). Those numbers are a proposal, see the pull request.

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
