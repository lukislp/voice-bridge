# ADR 0001: Voice-bridge architecture and the account-linking contract

- Status: accepted
- Date: 2026-12-02 (proposed); accepted 2026-12-02 with the decisions of section 20

## Context

A voice assistant talks to one backend per skill, and that backend belongs to the publisher of the
skill. A self-hosted server of an app therefore cannot be reached by its users' voice assistant on
its own. This bridge answers the assistant, lets each user link the skill to **their own** server,
and forwards each request to that server.

The bridge is built once and deployed once per app. The first and, for now, only instance is the
Amazon Alexa skill of StudyAtrium. It replaces `lukislp/studylife-alexa`, a Python service in the
owner's k3s cluster with an SQLite store of linking state, encrypted API keys and refresh tokens.
Its sibling and reference is `lukislp/push-relay` (same owner, same AWS account, same repository
standard); this ADR reuses its patterns and says where it departs from them.

Sources read for this ADR (fresh clones, `origin/main`, 2026-12-02):

| Repository | Commit |
| --- | --- |
| `lukislp/push-relay` | `5de439b99ddf1a73470d60c20a2d46efe566c2d1` |
| `lukislp/studylife-alexa` | `611131d0106895140d6f23c3ae6a6f2c5e7a0316` |
| `lukislp/studylife` | `157a90ace490b5316e8f6aa1d0c1481aee5b51cf` |

Amazon pages are cited where they are used. Section 19 lists what is still to be checked.

## 1. Decisions already taken

These were decided by the owner on 2026-12-02 and are not reopened here.

| Topic | Decision |
| --- | --- |
| Repository | `lukislp/voice-bridge`, public, English, the repository standard of push-relay (signed commits, Conventional Commits, CII/Scorecard files, lktec-bot automation where push-relay uses it). |
| Licence | As push-relay: the bridge under AGPL-3.0-only; parts meant to be embedded by other servers (`contract/`, `clients/`) under Apache-2.0. `REUSE.toml` assigns every file. |
| Language | Go. No official Alexa SDK: the request and response JSON and the request verification are implemented from Amazon's documentation. |
| Architecture | Pure core, ports, adapters, architecture tests, as push-relay. Clean architecture is the one hard requirement. |
| Deployment | **One codebase, one instance per app/skill**, as push-relay. Each instance has its own Lambda functions and function URL, its own Cloudflare Worker and link host, its own SSM key paths (`/voice-bridge/<app>/...`), its own profile, its own alarms and dashboard. Each skill function accepts only its own skill id. No endpoint serves several skills. |
| Skill code | **Separate from the generic core, in the same repository.** The core knows no app. App code lives in `skills/<app>/` and plugs into the core through a port. Each instance has its own binary `cmd/<app>`. Enforced by depguard and an architecture test. |
| State | **Stateless.** Authorization codes, access tokens and refresh tokens are encrypted, authenticated blobs. Keys live in SSM and rotate with the kid and activation-hour approach of push-relay ADR 0002. No database, no backups, no logs. |
| Accepted limit | Authorization codes cannot be strictly single use; this is bounded by a 5-minute lifetime, the client secret and PKCE. Revocation lives on the user's server: a `401` makes the user link again. |
| Entry points | Alexa invokes the skill function directly through the Alexa Skills Kit trigger, restricted to the skill id. The account-linking endpoints (authorize page, callback, token endpoint) go through a Cloudflare Worker in front of an IAM-signed Lambda function URL, as push-relay. |
| Region | `eu-west-1` only. |
| v1 scope | Every intent of today's skill, plus: the user's server time zone instead of a fixed `Europe/Berlin`; correct `en-GB` and other locales; the interaction model as files in the repository. Signed calls to the user's server come later. |
| Linked accounts | Several Amazon accounts per user are allowed: one key per link on the user's server, a new link never revokes the previous one (a later studylife change). |
| Amazon linking rules | PKCE on the Alexa side; refresh tokens valid for at least 180 days; old refresh tokens are not invalidated on refresh; the token endpoint answers within 4.5 s; no limit on linked clients. |
| Server choice | The user picks their own server while linking: an address field, as today, validated. |
| Server switch | **Default on** on every StudyAtrium server: the server ships the skill's OAuth client built in, behind `Alexa__Enabled` (default `true`), like the push relay switch. The server change is a later phase in `lukislp/studylife`. |
| Cut-over | Hard cut-over: the new skill goes live, the owner links it, the old skill is switched off, then `studylife-alexa` is archived and removed from the cluster. The old skill only ever had the owner as a user. |
| Skill name | The public name is decided later; section 15 lists criteria only. |
| AWS account | The push-relay account (its id is a repository variable, never in this repository), `eu-west-1`. |

Evidence from the old skill (owner, 2026-12-02): linking from the Alexa app on the owner's iPhone
redirected from the bridge's page to the owner's own StudyAtrium server domain, and the owner signed
in there **with a passkey** (StudyAtrium offered passkeys only at that time). The flow of section 6
uses the same browser hops (`studylife-alexa`, `oauth_provider.py`, `/authorize` → instance form →
`{instance}/connect/client/studylife-alexa` → `/oauth/studylife/callback`). Redirects to a server
domain the skill does not list, and passkeys in the Alexa app's in-app browser, are therefore treated
as **evidenced**, not as open risks.

Everything below was proposed by this ADR; the owner accepted it on 2026-12-02 together with the
answers of section 20.

## 2. Layers and repository layout

```text
cmd/<app>/                   wiring only: one binary per instance (cmd/studyatrium)
internal/core/               domain, no I/O: sealed tokens, kids and key rings, PKCE, server address
                             rules, the Alexa request and response model and its verification rules,
                             locale resolution
internal/ports/              Clock, Random, KeySource, Resolver, ServerClient, Skill, Profile types
internal/linking/            application layer: authorize, callback, token
internal/voice/              application layer: one skill request (verify, open token, dispatch, render)
internal/adapters/...        alexa (event JSON in and out), httpserver (link endpoints), ssmkeys,
                             keys (env, file), safehttp (the guarded client of section 7), system
                             (clock, randomness, resolver)
internal/architecture/       the architecture tests
skills/<app>/                the app: intents, the server calls they make, texts and locales,
                             the interaction model, the profile
contract/                    link.v1: what a server must offer so that a skill can link to it
infra/                       OpenTofu: bootstrap, modules, live/<app>
edge/                        Cloudflare Worker for the link host
```

`skills/studyatrium/` holds:

| Path | Content |
| --- | --- |
| `skills/studyatrium/*.go` | The `Skill` implementation: one handler per intent, the period and ECTS logic, the program name matching, the API calls of section 9. |
| `skills/studyatrium/texts/` | Strings per language (`de`, `en`) with locale-aware number and date formatting. |
| `skills/studyatrium/skill-package/` | The Alexa skill package in ASK CLI layout: `skill.json` (manifest, without secrets) and `interactionModels/custom/<locale>.json`. |
| `skills/studyatrium/profile.json` | The instance profile of section 3. |

One Go module serves the whole repository. A skill becomes a module of its own only if it
ever needs its own release cycle or licence.

Rules, enforced in CI (depguard rules in `.golangci.yml` plus `internal/architecture` tests, as
push-relay):

1. `internal/core` imports only the standard library.
2. Neither `internal/core` nor `internal/ports` imports an adapter, a cloud SDK or a vendor SDK.
3. `internal/linking` and `internal/voice` import the standard library, `internal/core` and
   `internal/ports` only.
4. **Nothing under `internal/` imports `skills/...`.** A skill imports the standard library,
   `internal/ports` and its own subpackages only: no adapter, no other skill, no network package.
   It reaches its server only through the `ServerClient` port.
5. No app id, app name, skill id or server path appears under `internal/` (a source scan, like
   push-relay's `check-forbidden.sh` rule for modules).
6. `cmd/<app>` is the only place that names a skill. It wires the core, the adapters, the skill and
   the profile.
7. Every adapter of a port passes that port's contract tests. Status (2026-12-04): done for the one port with
   more than one adapter, `KeySource` (env, file and ssm): `internal/portstest.KeySourceContract`, called from each
   adapter's tests. It found one real gap on its first run (the ssm source's "no keys" error did not match
   `ports.ErrNoKeys`), fixed with it. Deferred for `Upstream`, `Resolver` and `Clock`: each has exactly one
   production adapter (`safehttp`, the system resolver, `system`), so a shared suite would restate that adapter's own
   tests without catching a difference between adapters. The suite for a port is written with its second adapter.

The `Skill` port (sketch, to be settled in phase 1):

```go
type Skill interface {
    // Handle answers one intent. The core has already verified the request, opened the
    // access token and resolved the locale; the skill sees no token and no API key.
    Handle(ctx context.Context, req SkillRequest, server ServerClient) (SkillResponse, error)
}
```

`SkillRequest` carries the request type, intent name, slot values, the resolved locale, the
server's time zone and the dialog state. `ServerClient` performs `GET` and `POST` calls with a
relative path on the linked server: the core adds the origin and the API key header from the opened
token, and applies the guards of section 7. `SkillResponse` is speech, an optional reprompt, an
optional simple card, `shouldEndSession`, and the typed outcomes `link_required`
(the core turns it into a `LinkAccount` card) and `permission_missing`.

**Adding an app** is a new `skills/<app>/` folder with its profile and skill package, a
`cmd/<app>/` binary, and an OpenTofu instance under `infra/live/<app>/`, plus the owner's steps
(skill in the developer console, SSM keys, Worker, DNS). Nothing under `internal/` changes. An
app-specific need becomes a profile field any app could use, or a new adapter behind an existing
port; it never becomes a branch in the core.

**Vendor neutrality.** The core's linking flow is plain OAuth 2.0 (RFC 6749, RFC 7636) and is not
Alexa-specific. The Alexa request model sits in `internal/core/alexa` behind the `voice` use case;
another assistant would be another request model and another trigger adapter, with the same linking
flow and the same skills interface where it fits.

## 3. Instance profile

The profile is reviewed configuration, built into the instance's package (as push-relay's
`profiles/<app>.json`). It holds no user data and no secret.

| Field | Meaning (StudyAtrium value) |
| --- | --- |
| `app_id` | Key in the AAD of every token (`studyatrium`). |
| `platform` | `alexa`. |
| `skill_id` | The only skill id the skill function accepts (`amzn1.ask.skill.…`, set when the skill exists). |
| `link_host` | Host of the Worker (`voice.studyatrium.app`, decision Q1). |
| `alexa.client_id` | The client id Alexa sends; public. The client secret comes from the key source. |
| `alexa.redirect_uris` | The redirect URLs the developer console shows (one per Alexa region, for example `https://layla.amazon.com/api/skill/link/<vendor id>`). Exact match. |
| `alexa.client_auth` | `basic` (HTTP Basic, used by StudyAtrium) or `body`. |
| `server.client_id` | The built-in OAuth client on the user's server (`studyatrium-alexa`, decision Q6). |
| `server.paths` | `connect` (`/connect/client/{client_id}`), `client_info` (`/api/auth/oauth-clients/{client_id}`), `exchange` (`/api/auth/assertion-exchange`), `whoami` (`/api/auth/whoami`), `version` (`/api/system/version`). |
| `server.api_key_header` | `X-Api-Key`. |
| `server.ports` | Allowed ports (`[443]`, decision Q2). |
| `server.hosts` | Optional `allow` and `deny` host suffix lists (empty `allow` means any public host). |
| `server.max_origin_length` | Cap on the origin (200 characters), which bounds the token length. |
| `locales` | Supported locales and the language fallback (section 9.2). |
| `default_time_zone` | Used only when a server does not report its time zone (`Europe/Berlin`, today's behaviour). |
| `timeouts` | Per server call and per request budget (section 9.3). |

## 4. Identities and keys

| Key | Held by | Purpose | Rotation |
| --- | --- | --- | --- |
| Link key (32 bytes) | Bridge instance | Seals link state and authorization codes (AES-256-GCM); derives the PKCE verifier toward the user's server (HMAC-SHA-256). Two subkeys per kid through HKDF-SHA-256 (`crypto/hkdf`), so no key serves two algorithms. | 90 days, `kid` with activation hour; an old kid is retired one day after its successor activates (section 11). |
| Token key (32 bytes) | Bridge instance | Seals access and refresh tokens (AES-256-GCM). | 90 days; an old kid is retired 372 days after its successor activates (refresh lifetime of 365 days plus a 7-day margin). |
| Alexa client secret | Bridge instance and the Alexa developer console | Authenticates Alexa at the token endpoint. | Manual: a new secret is added to SSM under a new kid, then entered in the console; the old one is deleted once the console shows the new one. Every kid in the ring verifies. |
| Worker credential | Edge Worker of one app | Signs requests to that app's link function URL (SigV4). | Every 90 days, by the state machine of push-relay ADR 0002, section 4. |
| Server API key | The user's server | Per link, created by the user's server at the end of linking. | Revoked by the user on their server; the bridge never stores it. |

Keys reach the bridge through the `KeySource` port. On AWS the owner places them as SSM
`SecureString` parameters under `/voice-bridge/<app>/{link,token,client-secret}/<kid>` in
`eu-west-1`. OpenTofu refers to parameters by name and never holds a value. The deploy role is
denied `ssm:GetParameter*` on key paths. The skill function's role reads `token` only; the link
function's role reads `link`, `token` and `client-secret`.

## 5. Token format

All tokens have one shape:

```text
vb1.<type>.<kid>.<b64(nonce ‖ ciphertext ‖ tag)>
```

- `b64` is base64url without padding; `nonce` is 12 random bytes; `tag` is 16 bytes.
- `type` is `s` (link state), `c` (authorization code), `a` (access token) or `r` (refresh token).
- AEAD: AES-256-GCM with the link key (`s`, `c`) or the token key (`a`, `r`).
- AAD: `"voice-bridge.v1" ‖ 0x00 ‖ app_id ‖ 0x00 ‖ skill_id ‖ 0x00 ‖ type ‖ 0x00 ‖ kid`. A token of
  one type, one kid or one instance therefore never opens as another; a code cannot be presented as
  a refresh token, and a token of another app's instance fails even if keys were ever shared.
- Plaintext: a compact JSON object with short member names (below). Members a reader does not know
  are refused, not ignored, because only the bridge writes these blobs.
- Random 96-bit nonces stay far below the GCM limit of 2^32 messages per key at this volume, and
  keys rotate every 90 days.

| Type | Members | Lifetime |
| --- | --- | --- |
| `s` | `as` Alexa `state` (at most 2,048 bytes; Alexa sends about 1,100), `ri` index of the Alexa redirect URI in the profile, `cc` Alexa `code_challenge`, `o` server origin, `bb` browser binding (SHA-256 of the value of the binding cookie of section 6, 32 bytes, base64url), `n` 16-byte nonce, `exp` | 10 minutes |
| `c` | `k` server API key, `o` origin, `u` server user id, `tz` time zone, `cc`, `ri`, `iat`, `exp` | 5 minutes |
| `a` | `k`, `o`, `u`, `tz`, `iat`, `exp` | 1 hour (`expires_in: 3600`, Amazon's minimum) |
| `r` | `k`, `o`, `u`, `tz`, `iat`, `exp` | 365 days, sliding: each refresh issues a new one (decision Q3) |

The PKCE verifier toward the user's server is `b64(HMAC-SHA-256(K_pkce(kid), "pkce" ‖ 0x00 ‖ n))`
(43 characters). It is never sent to the browser; the callback recomputes it from the nonce inside
`s`.

Length estimate: with a 40-character origin and a 48-character API key, an access token is about
330 characters and a refresh token about 300. With the origin cap of 200 characters the worst case
is about 560 characters. Amazon's pages do not state a maximum token length; section 19 says how it
is checked.

What the format buys:

- Amazon stores the access and refresh tokens as part of the link, but sees neither the API key nor
  the server address: both are inside the ciphertext.
- An access token is useless outside Alexa: only Alexa can invoke the skill function (section 8).
- A refresh token is useless without the Alexa client secret (the token endpoint authenticates the
  client).

Accepted limits, stated in the privacy text:

- An authorization code can be redeemed more than once within its 5 minutes. Redeeming it needs the
  client secret and the PKCE verifier, which only Alexa holds.
- The bridge cannot revoke a token. A user who wants to cut a link revokes the key on their server
  (Connected services); the next skill request gets `401` and answers with a `LinkAccount` card, and
  the next refresh gets `invalid_grant`. Unlinking in the Alexa app deletes the tokens on Amazon's
  side; the key on the server stays until the user revokes it there.
- Old refresh tokens stay valid until their own expiry. Amazon asks not to invalidate old tokens
  before the new ones are confirmed as received
  ([requirements](https://developer.amazon.com/en-US/docs/alexa/account-linking/requirements-account-linking.html));
  a stateless bridge never invalidates anything, so the rule holds by construction.

## 6. Account linking, step by step

```text
Alexa app ──(1)──▶ Worker ──▶ link fn  GET /oauth/authorize            → address page
browser   ──(3)──▶ Worker ──▶ link fn  POST /oauth/authorize           → probes server, 303
browser   ──(5)──▶ user's server       /connect/client/<client id>     → sign-in, consent, 302
browser   ──(6)──▶ Worker ──▶ link fn  GET /oauth/callback             → exchange, 302 to Alexa
Alexa     ──(7)──▶ Worker ──▶ link fn  POST /oauth/token (code)        → tokens
Alexa     ──(8)──▶ Worker ──▶ link fn  POST /oauth/token (refresh)     → tokens
```

1. **Authorize.** The Alexa app opens
   `GET https://<link host>/oauth/authorize?response_type=code&client_id=…&redirect_uri=…&state=…&scope=…&code_challenge=…&code_challenge_method=S256`.
   The bridge checks `response_type=code`, `client_id` (constant time), `redirect_uri` against the
   profile list (exact match), `code_challenge` (43 base64url characters, method `S256`; Alexa
   implements PKCE per the
   [authorization code grant page](https://developer.amazon.com/en-US/docs/alexa/account-linking/configure-authorization-code-grant.html)),
   and the length of `state`. Before `redirect_uri` is validated, every error is a plain error page;
   the bridge never redirects to an unchecked address. After that, errors go back to Alexa as
   `error=invalid_request&state=…`. `scope` is ignored; the scopes are fixed by the server's client.
2. **Address page.** A small server-rendered page asks for the address of the user's own server.
   It is mobile friendly, has no pop-ups and no JavaScript alerts, loads nothing from another domain
   (fonts and icon are served from the link host), and shows its own errors (Amazon's login page
   rules). The Alexa parameters travel as hidden fields. Headers: a strict
   `Content-Security-Policy`, `Referrer-Policy: same-origin`, `Cache-Control: no-store`.
3. **Address check.** `POST /oauth/authorize` re-validates every Alexa parameter, normalises and
   validates the address (section 7), then probes the server: `GET <origin>/api/system/version`
   (proves a StudyAtrium server answers) and `GET <origin>/api/auth/oauth-clients/<server client id>`
   (the built-in client exists and is enabled). Failures render the page again with a specific
   message: not reachable, not a StudyAtrium server, or "voice assistants are switched off on this
   server; ask its operator" (`Alexa__Enabled=false`). The post is accepted only from the link page
   itself (`Origin` equal to `https://<link host>`, or no `Origin` and `Sec-Fetch-Site: same-origin`);
   otherwise it is refused with the generic error page (403) before any probe, and no cookie is set.
   The whole request, key load included, has one deadline, `timeouts.link_budget_ms` of the profile.
4. **Redirect to the server.** The bridge draws the browser binding (32 random bytes, the cookie
   value is their base64url form, 43 characters), seals `s` with the SHA-256 of that value as `bb`,
   derives the verifier `v` from its nonce, and answers `303` to
   `<origin>/connect/client/<server client id>?redirect_uri=https://<link host>/oauth/callback&state=<s>&code_challenge=<S256(v)>&code_challenge_method=S256`.
   The same response sets the binding cookie, a defence against link hijacking:
   `Set-Cookie: __Host-vb_bind=<value>; Path=/; Max-Age=600; HttpOnly; Secure; SameSite=Lax`
   (no `Domain`, so the `__Host-` prefix holds; the 600 seconds match the lifetime of `s`).
5. **Sign-in and consent on the user's server.** The user signs in on their own server (passkey or
   password) and approves the scopes. This is the existing generic connect flow
   (`studylife`, `AuthController.10.OAuthClients.cs`, PKCE S256 mandatory, exact redirect URI
   match). The server redirects to `https://<link host>/oauth/callback?state=<s>&assertion=<a>`,
   where `a` is single use and bound to the PKCE challenge. A refusal comes back as
   `error=access_denied`.
6. **Callback.** The bridge opens `s` (AAD, expiry). It then compares the SHA-256 of the incoming
   `__Host-vb_bind` cookie with `bb` in constant time, before any redirect (a refusal from the
   server included) and before any token exchange; a missing or different cookie is a plain error
   page (HTTP 400, "other browser"), because the link was started in another browser. A connect
   URL that reaches someone else therefore cannot link the sender's assistant account to the
   receiver's server. The bridge recomputes `v`, and calls
   `POST <origin>/api/auth/assertion-exchange` with the assertion and `v`, which returns the user id
   and a new API key. In parallel it reads the server's time zone from `GET <origin>/api/system/version`
   (the server change of section 14). It seals `c` and answers `302` to the Alexa redirect URI from
   the profile (`ri`) with `code=<c>&state=<as>`, and on this success clears the binding cookie
   (`Max-Age=0`, empty value). A refusal from step 5 goes back to Alexa as
   `error=access_denied&state=<as>` (cookie checked, not cleared); a server failure renders an
   error page with a retry link.

   The Worker passes exactly this one cookie and nothing else: on `GET /oauth/callback` it forwards
   only `__Host-vb_bind=<value>` from the browser's `Cookie` header (a value that is empty, over 64
   characters, outside base64url or repeated is dropped), and from the function's response it passes
   only a `Set-Cookie` of that name with the attributes above (on `POST /oauth/authorize` and
   `GET /oauth/callback` only). `edge/README.md` has the exact rules.
7. **Token, authorization code.** Alexa calls `POST /oauth/token` with
   `grant_type=authorization_code`, `code`, `redirect_uri`, `code_verifier` and HTTP Basic client
   credentials. The function URL's SigV4 signature needs the `Authorization` header, so the Worker
   moves the client's `Basic` value into the header `X-VB-Client-Authorization`, signs the call with
   its own `Authorization`, and never copies a client-supplied `X-VB-*` header; the function reads
   the credentials from `X-VB-Client-Authorization` (with `alexa.client_auth = body` they stay in
   the form). The bridge checks the client secret against every kid in the ring (constant time),
   opens `c`, checks its expiry, that `redirect_uri` is the one at index `ri`, and that
   `S256(code_verifier) = cc`. It answers
   `{"access_token":…, "token_type":"bearer", "expires_in":3600, "refresh_token":…}` with
   `Cache-Control: no-store`. No network call is made, so the answer is fast.
8. **Token, refresh.** `grant_type=refresh_token`. The bridge opens `r`, then calls
   `GET <origin>/api/auth/whoami` and `GET <origin>/api/system/version` in parallel with a joint
   budget of 2.5 s. A `401` or `403` from `whoami` answers `invalid_grant` (the user revoked the
   key: the link ends, as Amazon expects `invalid_grant` only when the link should break). Success
   issues a new `a` and a new `r` with the time zone just read. A timeout, a network failure or a
   `5xx` still issues new tokens, carrying over the time zone of the old refresh token
   (decision Q4): an unreachable server must not end a link, and a revoked key is caught at the next
   skill request anyway.

Errors of the token endpoint follow RFC 6749, section 5.2. `invalid_grant` is used only when the
link should end (code or refresh token that does not open or has expired, PKCE mismatch, revoked
key); the bridge's own failures (key source unavailable) are `5xx`, never `invalid_grant`.

Time budget of the token endpoint (Amazon: 4.5 s): Worker and SigV4 about 50 ms, a cold start of a
Go binary on `provided.al2023` about 100 to 300 ms, key ring read on cold start one SSM call
(bounded at 1 s for a reload; the first load of a fresh instance may take up to 4 s, always within
the caller's deadline, because 1 s proved too short on a cold function, amendment of 2026-12-03),
the server calls of step 8 at most 2.5 s. The total stays below 4.5 s, and a
handler deadline of 4 s answers whatever is ready.

## 7. Choosing and validating the server address

The address is typed by a user; the bridge then makes outgoing calls to it from AWS. Every rule
below is a pure function in `internal/core` with table tests, except the dialer, which is the
`safehttp` adapter.

**Normalisation.** Trim; add `https://` when no scheme is given; parse. Lower-case the host, strip
one trailing dot. Keep the origin only: a path other than `/`, a query or a fragment is refused with
a hint.

**Refused outright:** any scheme other than `https`; user info (`user@host`); a port outside
`server.ports`; an IP literal (v4 or v6); a host that is not ASCII letters, digits, hyphens and dots
(punycode typed as `xn--…` is accepted; Unicode input is refused with a hint, which keeps the core
free of an IDNA library); fewer than two labels; a label over 63 or a host over 253 characters; the
suffixes `localhost`, `local`, `internal`, `lan`, `home.arpa`, `test`, `example`, `invalid`,
`onion`, `alt`; a host on the profile's `deny` list or, when `allow` is set, not on it; an origin
longer than `server.max_origin_length`.

**Resolution.** Every A and AAAA address must be public. Refused: unspecified, loopback, private
(RFC 1918), shared (100.64.0.0/10), link-local (169.254.0.0/16, which includes the instance metadata
address, and fe80::/10), unique local (fc00::/7), multicast, broadcast, documentation and
benchmarking ranges, 0.0.0.0/8, 240.0.0.0/4, and IPv4 addresses embedded in IPv4-mapped, NAT64,
6to4 and Teredo IPv6 addresses (checked as IPv4). One refused address refuses the host.

**Connection.** The `safehttp` client dials only an address that passed the check, and checks again
at connect time inside its `DialContext`, which defeats DNS rebinding between check and use. TLS 1.2
or newer against the system roots with SNI set to the host; no proxy from the environment; redirects
are never followed (a `3xx` is a failure); responses are capped (4 KiB for the probes, 256 KiB for
API calls; a longer answer is its own failure, `ports.ErrReplyTooLarge`, so a skill can say what
happened); every call has a timeout. The same client is used on every skill request: the origin in
a token was valid at link time, but DNS can change, so the address rules run on every connection.

**Abuse.** The Worker limits `POST /oauth/authorize` and `/oauth/token` per client IP (a keyed hash,
as push-relay claim E1). A Lambda function outside a VPC has no route to private networks; the
rules above do not rely on that.

## 8. Verifying Alexa requests

Alexa calls the skill function through the Alexa Skills Kit trigger
([hosting a skill as a Lambda function](https://developer.amazon.com/en-US/docs/alexa/custom-skills/host-a-custom-skill-as-an-aws-lambda-function.html)).

1. **At the platform.** The only resource policy on the skill function is
   `lambda:InvokeFunction` for the principal `alexa-appkit.amazon.com` with
   `event_source_token = <skill id>`. A trigger without the token would override those with one, so
   an infrastructure test refuses any permission without it. The skill function has no function
   URL.
2. **In the code** (the security-testing page requires the skill id check for Lambda-hosted skills,
   [security testing](https://developer.amazon.com/en-US/docs/alexa/custom-skills/security-testing-for-an-alexa-skill.html)):
   - `context.System.application.applicationId` equals the profile's `skill_id`, and
     `session.application.applicationId`, when present, equals it too;
   - `version` is `1.0`;
   - `request.timestamp` is within 150 seconds of the function's clock (Amazon's tolerance for
     HTTPS endpoints, kept here as defence in depth);
   - the request type is one the core knows; the body is decoded strictly and capped.

   A request that fails a check gets no skill response (the function returns an error), and the
   skill never runs.
3. **Signature of the request** (`SignatureCertChainUrl`, `Signature-256`) applies only to HTTPS
   endpoints and is not implemented. If an HTTPS runtime adapter is ever added, it must implement
   it first; the core already models the rule as a separate verifier.
4. **The access token.** `context.System.user.accessToken` is opened with the token key ring. A
   missing token, one that does not open or one that has expired answers with a `LinkAccount` card
   and a short spoken prompt. The skill runs only with an opened token, except for the intents it
   declares link-free (`Skill.LinkFree`: help, stop, cancel, fallback, yes, no, navigate home),
   which certification requires to work without a link. Those run with `Linked` false, the
   profile's default time zone and a server client that refuses every call.

Skill events (enable, disable, link, unlink) are not subscribed in v1: there is nothing to clean up
(decision Q13).

## 9. The StudyAtrium skill

### 9.1 Intents and server calls

All calls carry the header `X-Api-Key` and go to the origin inside the access token.

| Intent | Slots | Server call(s) |
| --- | --- | --- |
| `LaunchRequest`, `TestIntent` | - | none |
| `CoursesIntent` | - | `GET /api/metrics/summary` (`currentSemester`); a server without that field: `GET /api/courses` |
| `TimerStatusIntent` | - | `GET /api/timerstate` (read only) |
| `StudyTimeIntent` | `TimePeriod` (today, yesterday, this week, last week, this month, last month) | `GET /api/metrics/summary` (with `now=` for yesterday and last month); on a server without `hours.today` also `GET /api/sessions/history` and `GET /api/courses` (contract link.v1, section 7) |
| `RecentSessionsIntent` | - | `GET /api/sessions/history?days=7` |
| `NextSessionIntent` | - | `GET /api/sessions?from=<now, rounded up to the next second>&limit=1` |
| `CourseGoalsIntent` | - | `GET /api/coursegoals` |
| `StudyProgramsIntent` | - | `GET /api/studyprograms` |
| `ProgramProgressIntent` | `ProgramName` (optional) | with a name: `GET /api/studyprograms`, then `GET /api/metrics/summary?program=<id>` (`0` for the built-in program); without one: `GET /api/metrics/summary` (the active program) |
| `SearchNotesIntent` | `SearchQuery` | `GET /api/notes/search?q=<query>&limit=5&content=false` |
| `NotesOverviewIntent` | - | `GET /api/notes?limit=0`; an empty answer without `X-Total-Count`: then `GET /api/notes` |
| `CreateNoteIntent` | `NoteContent` | `POST /api/notes` (the only write) |
| `AMAZON.HelpIntent`, `AMAZON.FallbackIntent`, `AMAZON.CancelIntent`, `AMAZON.StopIntent`, `AMAZON.NavigateHomeIntent`, `AMAZON.YesIntent`, `AMAZON.NoIntent`, `SessionEndedRequest` | - | none (they also work without a link) |

The note and session lists have no size bound on the server, and an answer over the 256 KiB cap
(section 7) is not read. So the three list calls use StudyAtrium's opt-in list limits (`limit`,
`content=false`, `from`, the count in the `X-Total-Count` header; contract link.v1, section 7),
which need no scope of their own. A server without them sends the whole list as before and the
skill counts it; when that list is over the cap, the skill says the server sent more than it reads
and that an update fixes it, instead of "not reachable". An answer without the header is never
turned into a count the limit may have cut (a proxy can drop the header of a new server): an empty
answer to `limit=0` is checked with one call without parameters, and five search hits are "at
least five".

The behaviour of each intent is ported from `studylife-alexa/src/studylife_alexa/handlers.py`
(period windows, ECTS arithmetic, fuzzy program match, session filters), with its tests. As today,
there is no delete, no edit and no timer start or stop.

### 9.2 Locales

Today every locale other than `de-DE` and `en-US` is answered in German (`strings.py`,
`get_strings`). v1 resolves the locale in the core: an exact match of a supported locale, else the
language (`de-*` → German, `en-*` → English), else English. Dates, times and decimals are formatted
for the full locale (`en-GB` says "2 December", `en-US` "December 2"). The interaction model for
each published locale is a file under `skills/studyatrium/skill-package/interactionModels/custom/`;
launch set `de-DE`, `en-US`, `en-GB`, then `en-CA`, `en-AU`, `en-IN` (decision Q11). One
default endpoint in `eu-west-1` serves every locale (Amazon: the endpoint follows the device region
and falls back to the default endpoint,
[multiple languages](https://developer.amazon.com/en-US/docs/alexa/custom-skills/develop-skills-in-multiple-languages.html)).

### 9.3 Time zone

StudyAtrium stores naive local timestamps and assumes one time zone per server (`studylife`,
`docs/ARCHITECTURE.md`, "Single-Timezone Invariant"; the container pins `TZ=Europe/Berlin`). Today's
skill computes "today" and "this week" in its own container time zone, which is wrong for any server
in another zone. v1 computes every window in the **server's** time zone: the server reports its IANA
time zone in `GET /api/system/version` (`timeZone`, the server change of section 14), the bridge
reads it at linking and at every refresh and carries it in the access token (`tz`). A server that
does not report it yet gets the profile's `default_time_zone`. Go's `time.LoadLocation` uses the
embedded `time/tzdata` package, so the function needs no zone files.

Timeouts: 4.5 s per server call and a request budget of 6 s (Alexa waits about 8 s for a skill
response; 3 s per call proved too short for the first call after idle, amendment of 2026-12-03).
A `401` answers with a `LinkAccount` card, a `403` (missing scope) with a spoken hint to
check the skill's permissions on the server, a timeout or `5xx` with "your server is not reachable
right now".

## 10. Privacy

### 10.1 What passes through whom

| Party | Sees | Keeps (as far as the publisher configures) |
| --- | --- | --- |
| Amazon | Voice, transcript, intent and slot values (including note text and search terms), the bridge's spoken answers, the opaque tokens | Its own retention; not configurable by the publisher. Amazon never sees the API key or the server address in clear. |
| Cloudflare (link host only) | The Alexa linking parameters, the typed server address, the sealed `state`, the binding cookie, the assertion on the callback, codes, tokens, the client secret in the Basic header (TLS ends at Cloudflare) | Workers Logs and Logpush off, no storage binding; Cloudflare's own platform data is not configurable. |
| AWS Lambda (`eu-west-1`) | Everything in transit: slot values, the server's answers (study data), the API key in memory | Nothing: no log group, `logs:PutLogEvents` denied, no disk writes, no store. |
| The user's server | Calls from AWS addresses with the API key; the bridge's link host as the redirect target | Its own data and the key per link (Connected services). |

Stored by the bridge: **nothing**. No database, no file, no backup, no log. The tokens that make a
link work are held by Amazon, encrypted so that Amazon cannot read the key or the address.

### 10.2 Draft claims register (`docs/privacy-claims.md`, phase 2)

As push-relay ADR 0001, section 11: each sentence of the privacy text gets a row with the code and
the automated test that make it true; a claim without evidence is removed. The register is
[docs/privacy-claims.md](../privacy-claims.md). Outline:

| # | Claim | Evidence (planned) |
| --- | --- | --- |
| 1 | The bridge writes no request log; nothing reaches a log sink. | Capture test over the whole flow, plus import scan. |
| 2 | A request writes nothing to disk. | Working and temporary directory stay empty across every flow. |
| 3 | The bridge keeps no per-request state. | Snapshot of every reachable field before and after a run. |
| 4 | No response or redirect repeats an API key, an assertion, a verifier or the server address, other than the redirect to the server the user typed. | Scan of every response and `Location` header, refusals included. |
| 5 | An API key and a server address leave the bridge only inside a sealed token or toward that server. | End-to-end test with a fake server and a fake Alexa. |
| 6 | A token opens only in the instance, for the type and with the kid it was sealed for. | AEAD vectors with tampered AAD members. |
| 7 | The bridge calls only the server named in the token or typed by the user, and only a public HTTPS address. | Table tests of section 7, dialer tests with a rebinding resolver. |
| 8 | The skill function answers only requests for its own skill id. | Core test; infra test of the trigger's `event_source_token`. |
| 9 | Key material never appears in an error, a response or the health state. | As push-relay claim 8. |
| C1 | No log group exists and the roles deny log writes. | `tftest` plus `check-forbidden.sh`. |
| C2 | The link function URL refuses unsigned calls. | Phase 3 gate. |
| E1–E3 | The Worker stores and logs nothing and hands no raw address to the rate limiter. | As push-relay E1, E3, E4. |
| P | What Amazon, Cloudflare and AWS keep on their side. | Not provable here; the text names them as recipients. |

The legal texts change in phase 4: the publisher operates the bridge for the transit processing,
AWS and Cloudflare are processors, Amazon is a recipient, nothing is stored, revocation happens on
the user's server. The old statements about purging the Alexa add-on on account deletion go away,
because there is nothing left to purge.

## 11. Key rotation

The model of push-relay ADR 0002, section 3, applies unchanged:

- A kid is `YYYYMMDDHH-n` and signs from that full UTC hour; the older day form also works. The
  bridge loads a new kid as soon as it exists, verifies with it at once, and seals with it only from
  its activation time. `CurrentKID(keys, now)` is the same pure function.
- Only one region exists, so the partial-write cases between two regions disappear; the planner
  keeps the no-overwrite and never-delete-the-current-kid invariants.

| Key type | Last token sealed with `k` | Last use of such a token | Retire `k` at |
| --- | --- | --- | --- |
| link | at `A(succ)` | a code 5 minutes later, a state 10 minutes later | `A(succ) + 1 d` |
| token | at `A(succ)` | a refresh token 365 days later | `A(succ) + 372 d` |
| client secret | manual (section 4) | - | when the console carries the new secret |

With a 90-day cadence the token ring holds at most six kids, far below the adapter's limit of 50
per type. The tool is push-relay's `cmd/rotate` design: a pure planner, dry run by default, no value
in any log. Decision Q9: copy the planner and adapters into this repository in phase 3 and decide
later whether a shared module is worth it.

## 12. Infrastructure

| Item | Decision |
| --- | --- |
| Functions | Two per instance: `voice-bridge-<app>-skill` (Alexa trigger only, no URL) and `voice-bridge-<app>-link` (function URL). Same zip, `provided.al2023`, arm64, the binary `bootstrap` built from `cmd/<app>`, the mode chosen by an environment variable. Runtime adapter: the Lambda Web Adapter layer as in push-relay, with the Alexa event on its pass-through path (decision Q10). Memory 128 MB; timeout 7 s (skill) and 10 s (link, see the amendment of 2026-12-04). |
| Entry | Skill: the Alexa trigger with `event_source_token`. Link: function URL with `AWS_IAM`, invoked only by the Worker's IAM user (`lambda:InvokedViaFunctionUrl`). |
| Edge | Worker `voice-bridge-edge-<app>` on `voice.studyatrium.app` (decision Q1); route allow-list `/oauth/authorize`, `/oauth/callback`, `/oauth/token`, `/static/*`, `/healthz`; SigV4 to the function URL; per-IP limits; Workers Logs and Logpush off. The Worker builds the request headers to the function from scratch: `content-type` on POST routes, `X-VB-Client-Authorization` on `POST /oauth/token` (section 6, step 7), the `__Host-vb_bind` cookie on `GET /oauth/callback` only (step 6), one normalised `Accept-Language` tag (`de` or `en`, never the client's header) on the page routes, `Origin` and `Sec-Fetch-Site` on `POST /oauth/authorize` only (each checked against the origin the request arrived at, so the client's own string is never forwarded), and the signer's headers; nothing else of the client's is forwarded. Port 443 and a publicly trusted certificate, as Amazon requires. |
| Roles | One execution role per function under a `voice-bridge-*` permission boundary; SSM read on its own key paths only; `logs:*` denied. |
| Keys | SSM `SecureString` under the AWS-managed key, `/voice-bridge/<app>/...`; values never in OpenTofu. |
| Concurrency | Reserved concurrency of a few executions per function if the account quota allows; otherwise none and the throttle metric on the dashboard. |
| Alarms | The account's free quota is 10 alarms and push-relay uses 8. Decision Q14: two alarms, `Errors` on each function, to the topic `voice-bridge-<app>-alarms`. Throttles and invocations go on the dashboard (free quota: 3 dashboards per account). |
| Budget | The account budget (1 USD) of push-relay's baseline covers both repositories; no second budget. |
| Deploy | GitHub Actions through OIDC; the trust pins this repository's id, the owner id and a protected environment with a required reviewer. |
| State | Its own S3 state bucket (encrypted, versioned, public access blocked, native locking), readable only by this repository's deploy role. |

**Forbidden list.** `infra/scripts/check-forbidden.sh`, copied from push-relay: no API Gateway,
Secrets Manager, customer-managed KMS keys, DynamoDB, NAT gateways, ECR, CloudWatch log groups, SSM
parameters with values, data sources that read secrets, generated keys or IAM access keys; no
managed policy attachments in the instance and edge modules; no app name in a module. Added for
this repository: a function URL with `authorization_type = "NONE"`, an `aws_lambda_permission` for
`alexa-appkit.amazon.com` without `event_source_token`, and any second region.

**Account baseline (decision Q7): an app-scoped bootstrap in this repository.** `infra/bootstrap`
here creates only what belongs to voice-bridge: its deploy role (trusted for this repository only),
the `voice-bridge-*` execution and edge boundaries, its rotation role and its state bucket. It
reads the account's GitHub OIDC provider as a data source (an account has one per URL; push-relay's
baseline owns it) and relies on push-relay's account budget. Reasons: each repository's deploy role
can then reach only its own prefix, a change to one repository's baseline cannot widen the other's
trust, and push-relay needs no change. The deploy roles of the two repositories must not be able to
change each other's roles or users; phase 3 adds a `tftest` for that in this repository and checks
the push-relay side by reading its baseline policy. The alternative, one shared multi-repository
baseline in push-relay, is in section 17.

## 13. Failure modes

| Failure | Effect | Handling |
| --- | --- | --- |
| User's server down or slow | Skill answers "not reachable"; refresh still issues tokens | Section 6, step 8; section 9.3. |
| User revoked the key | `401` | `LinkAccount` card; `invalid_grant` on the next refresh. |
| Server switched `Alexa__Enabled` off | Linking refused at step 3; existing keys refused by the server (decision Q12) | Clear message; link card on the next request. |
| Key source unreadable on cold start | Link and skill function cannot open tokens | `/healthz` loads the keys and answers `503` while they are missing; the Lambda Web Adapter's readiness check therefore fails the start, which counts as a function error and raises the `Errors` alarm (amendment of 2026-12-04; before, a key failure was a normal answer and no alarm fired). A warm function whose reload fails keeps its old keys. |
| A kid deleted too early | Tokens of that kid stop opening | Planner invariants and retire windows of section 11; a `LinkAccount` card is the user-visible worst case. |
| Worker credential broken | Linking and refresh fail with `5xx`; skill requests keep working until access tokens expire | Rotation state machine with proofs; alarm. |
| Cold start on the token path | Up to a few hundred milliseconds | Budget of section 6; Go binary, no SDK. |
| Alexa sends no PKCE challenge | Step 1 refuses | Amazon documents PKCE; the first real linking proves it (section 19). |
| DNS of a server changes to a private address | Calls refused | Section 7, check at connect time. |
| Amazon rotates its redirect URLs | Step 1 refuses | Profile change and redeploy; the developer console shows the current list. |
| Clock skew of the function | Requests refused as stale | 150 s window; Lambda clocks are NTP-synchronised. |

## 14. The default-on server switch (later phase, `lukislp/studylife`)

The shape, modelled on `PushRelayOptions` (`IntegrationOptions.cs`, `Enabled = true`, built-in
address, operator switch):

- `AlexaOptions.Enabled` (`Alexa__Enabled`, default `true`).
- A built-in, pre-approved OAuth client `studyatrium-alexa` (decision Q6) with the redirect URI
  `https://voice.studyatrium.app/oauth/callback` and the scope set of today's skill: read the course
  catalog, live timer state, session history, course goals, study programs and the metrics summary,
  search notes, create notes. It is not configuration; it ships with the server, as the relay
  address does.
- For this client, a new connect **adds** a key instead of revoking the previous one (Amazon: do not
  limit linked clients). Every key is listed in Connected services with its creation date and can be
  revoked one by one.
- `GET /api/system/version` gains `timeZone` (the IANA id of the server's zone).
- `GET /api/system/capabilities` gains an `alexa` flag, so that the clients can show or hide the
  Alexa entry.
- With the switch off, `GET /api/auth/oauth-clients/studyatrium-alexa` answers `404`, the connect
  flow refuses the client, and existing keys of the client are refused with `401` (decision Q12).
- The old `AddonPurgeTarget.Alexa` with its options, outbox action handling, Kubernetes settings and
  network policy egress are removed in phase 5: the new bridge holds nothing to purge.

## 15. Amazon certification points

From the pages cited above and the
[launch checklist](https://developer.amazon.com/en-US/docs/alexa/devconsole/launch-your-skill.html):

- Privacy policy URL (required with account linking) and terms of use URL: pages on the StudyAtrium
  legal site, phase 4.
- Testing instructions with working credentials for **each locale**, and how linking works for a
  self-hosted server (decision Q8 for the tester account).
- Login page: HTTPS on port 443, mobile friendly, no pop-ups, no JavaScript alerts, its own error
  messages; every domain it loads content from is in the Domain List (the address page loads only
  from the link host).
- Account linking: authorization code grant, `state` echoed, all Alexa redirect URLs registered,
  access tokens of at least one hour, refresh tokens of at least 180 days, `invalid_grant` only to
  end a link, answers within 4.5 s.
- Skill id check for a Lambda endpoint (section 8).
- Privacy and compliance answers: personal information yes (study data of the user's own server),
  not directed to children (a skill with account linking cannot be), no advertising, export
  compliance.
- **Criteria for the public skill name** (the owner decides later): two words Alexa recognises
  reliably in German and English; not a generic phrase Amazon rejects as an invocation name; clearly
  related to StudyAtrium for discovery; no third-party brand; checked in EUIPO and DPMA like the
  StudyAtrium name.

## 16. Migration and cut-over

1. Phases 1 to 4 build, deploy and certify the new skill. The old skill keeps running meanwhile.
2. The owner enables the new skill on his Alexa account and links it to his server (this is also the
   token length check of section 19).
3. The owner disables the old skill in the developer console and unlinks it in the Alexa app.
4. On the owner's server: revoke every `studylife-alexa` key in Connected services; remove the
   `studylife-alexa` client registration.
5. Cluster: delete the `studylife-alexa` Flux kustomization, deployment, PVC, Tailscale Funnel
   ingress and tag, SealedSecret and network policies. The PVC's Velero backups expire on their own
   schedule; the encrypted keys in them are already revoked by step 4.
6. `studylife`: remove the purge target and its configuration (section 14).
7. `studylife-alexa`: a final README pointing to this repository, then archive.

There is no data migration: the new bridge stores nothing, and the owner links once.

## 17. Alternatives considered

| Alternative | Why not |
| --- | --- |
| Keep `studylife-alexa` and harden it | It needs a store, backups, a purge route that self-hosted servers cannot reach, and a cluster ingress; it misses several Amazon rules (no PKCE toward Alexa, 90-day refresh tokens, immediate refresh-token invalidation, 10 s upstream timeout on the token path). |
| A small store (DynamoDB) for codes and tokens | Single-use codes and revocation at the bridge, at the price of data at rest, backups, retention and a purge path. DynamoDB is on the forbidden list for cost and privacy reasons. |
| Alexa-hosted skill | Fixed old runtimes (Node.js 16, Python 3.8), no control over the region, cannot host our OAuth endpoints, not buildable with OpenTofu. |
| Official ASK SDK (Node.js, Python, Java) | Not available for Go; the owner chose Go and no SDK. The request JSON and the skill id check are small. |
| Python on Lambda (reuse more code) | The owner chose Go, which matches push-relay's tooling, layers and rotation tool. |
| Link endpoints on a public function URL (`NONE`) | Every call would invoke the function; push-relay's deploy role forbids it, and no custom domain without an edge. |
| API Gateway for the link endpoints | Costs outside the free tier after 12 months; forbidden list. |
| One shared endpoint for several skills | One faulty or abused skill would affect all; keys, quotas and alarms could not be separated; the skill id check would become a list. The owner chose one instance per skill. |
| A shared multi-repository baseline in push-relay | Couples the release cycles of two repositories and widens one deploy role's trust to two repositories. |
| Two regions with failover (as push-relay) | Alexa calls one Lambda ARN per endpoint region; there is no edge in front of the skill function to fail over. At this load one region suffices. |
| Pairing code from the app instead of an address field | Needs a store or a server round trip; the address field is proven by the old skill. A deep link that pre-fills the field can come later. |

## 18. Phased plan

Each phase ends with a gate; the next phase starts only after the owner's OK. Each PR ships green.

### Phase 0: foundations (this PR and the next)

1. This PR: ADR 0001, repository standard files, docs CI.
2. `contract/link.v1/README.md`: what a server must offer (client, connect, exchange, whoami, version
   with `timeZone`), Apache-2.0. The `contract/` directory and its licence exist from this PR.

*Gate:* ADR accepted and the questions of section 20 answered (both done on 2026-12-02).

### Phase 1: core, ports, skill (no AWS)

3. Go skeleton: module, `.golangci.yml` with depguard rules, `internal/architecture` tests, CI `lint`
   and `test` jobs as push-relay.
4. `internal/core`: sealed tokens with vectors, key rings and `CurrentKID`, PKCE, server address
   rules, locale resolution.
5. `internal/core/alexa` and `internal/voice`: request model, verification, response rendering,
   the `Skill` port.
6. `internal/linking`: authorize, callback, token use cases against fakes; the 4.5 s budget test.
7. `skills/studyatrium`: intents, texts, time zone handling, ported tests; `skill-package/` with the
   interaction models for the launch locales.
8. Adapters: `safehttp` (with a rebinding resolver test), `httpserver`, `alexa` event adapter,
   `keys` (env, file), `system`; `cmd/studyatrium`.

*Gate:* the whole flow runs locally against a StudyAtrium test instance through the HTTP adapter
and a fake Alexa; the architecture tests prove the core imports no skill.

### Phase 2: privacy evidence and the server

9. `docs/privacy-claims.md` and its tests (section 10.2).
10. `lukislp/studylife`: `Alexa__Enabled`, the built-in client, several keys per link, `timeZone`,
    the capability flag (section 14).

*Gate:* the test instance links end to end against the local bridge; every claim has a test.

### Phase 3: infrastructure and edge

11. `infra/bootstrap` (app-scoped baseline, section 12), `infra/modules`, `infra/live/studyatrium`,
    `check-forbidden.sh`, `tftest` for the trigger token, the IAM-only URL and the role separation.
12. `edge/`: the Worker for the link host, logs off, limits, SigV4.
13. `ssmkeys` adapter, deploy workflow, rotation tool and workflow (copied design of push-relay
    ADR 0002), runbooks under `docs/ops/`.

*Gate:* an unsigned call to the link URL is refused without an invocation; the skill function has
only the Alexa trigger with the token; no log group exists; the budget alert is unchanged; the
first rotation exercise passed.

### Phase 4: texts, development skill, certification

14. `lukislp/legal`: the Alexa bridge section; skill privacy policy and terms pages.
15. The owner creates the skill in the developer console from `skill-package/`, enables it for
    testing, and links it once (section 19).
16. Certification submission with the tester access of decision Q8.

*Gate:* first real linking passed, certification passed.

### Phase 5: cut-over and cleanup

The steps of section 16.

*Gate:* the old skill is disabled, the cluster holds no `studylife-alexa` resource, the repository
is archived.

## 19. Checks before freezing the contract

Already evidenced (section 1): redirects from the bridge's page to an arbitrary server domain inside
the Alexa app's in-app browser, and passkey sign-in there. No separate spike is needed.

**One remaining check: the maximum token length.** Amazon's pages state none, and the new tokens are
longer than the old ones (about 330 characters for the owner's server, at most about 560). The check
happens at the **first real linking of the new skill** (phase 4, step 15), not as a separate spike.
Owner steps on the iPhone:

1. In the Alexa app: More → Skills & Games → Your Skills → Dev, open the new development skill and
   tap Enable to use.
2. On the bridge's address page, type the address of your StudyAtrium server and continue.
3. Sign in on your server with your passkey and approve the permissions.
4. Expect the Alexa app's "successfully linked" page. A failure here, with the bridge's
   test suite green, points at the code or token handling: note the exact message shown.
5. Say "Alexa, öffne *(invocation name)*" and then "wie viele Kurse habe ich". A correct answer proves
   that Amazon stored the access token whole and sent it back (it would not open otherwise).
6. Wait for more than one hour, then ask again. A correct answer proves the refresh token round trip.
7. Only if steps 4 to 6 work: the development instance has a profile switch that pads every token to
   1,024 characters; after the switch is deployed, unlink and repeat steps 2 to 5 once. This proves
   a margin of about twice the worst case. The switch is refused by the production profile.

Also checked by these steps, without extra work: Alexa sends a PKCE challenge (step 1 of section 6
refuses a request without one) and the token endpoint answers in time.

## 20. Decisions (owner, 2026-12-02)

The proposal listed fourteen open questions. The owner accepted every recommended answer on
2026-12-02:

| # | Question | Decision | Reason |
| --- | --- | --- | --- |
| Q1 | Link host name | **`voice.studyatrium.app`** (not `alexa.studyatrium.app`) | Vendor neutral, matches `push.studyatrium.app`, and the same host can serve another assistant later. |
| Q2 | Ports for a user's server | **443 only** (not any port) | A server reachable from the Alexa app's browser is almost always on 443 behind a reverse proxy, and it is the narrowest SSRF surface. The profile field `server.ports` can widen it later. |
| Q3 | Refresh token lifetime | **365 days, sliding** (not never, not 180 days) | Meets Amazon's at-least-180-days rule and its one-year inactivity allowance; an unused link ends after a year by itself. |
| Q4 | Refresh while the user's server is unreachable | **Issue new tokens anyway** (not `5xx`) | An outage must not end a link; a revoked key is still caught (`401`) at the next request. |
| Q5 | Source of the time zone | **The server reports `timeZone`** (not the Alexa device time zone, not both) | The server's naive timestamps are in the server's zone, so that is the correct one; the device zone can differ. |
| Q6 | Server OAuth client id | **New `studyatrium-alexa`** (not `studylife-alexa`) | A clean cut that cannot collide with old keys, and the new brand. |
| Q7 | Account baseline | **App-scoped bootstrap in this repository** (not an extension of push-relay's baseline) | Reasons in section 12. |
| Q8 | Access for Amazon's certification testers | **A dedicated review instance** with a password account per locale and seeded demo data (not the public demo, not the owner's production server) | The owner's server holds only his personal data and passkeys; the review instance is reset after review and allows passwords. The credentials go only into the certification form. |
| Q9 | Rotation tool | **Copy push-relay's planner and adapters** for now (a shared Go module later, once both copies are stable) | One proven design, no cross-repository coupling yet. |
| Q10 | Lambda runtime adapter | **Lambda Web Adapter layer** as push-relay, with the Alexa event on the pass-through path (not an own Runtime API client) | The same deployment shape, modules and runbooks as push-relay; an own client stays possible behind the same port. |
| Q11 | Launch locales | **`de-DE`, `en-US`, `en-GB`**; the other English locales right after certification | Each locale needs tester credentials. |
| Q12 | Existing keys when `Alexa__Enabled` is switched off | **Refused (`401`)** | "Off" means off; users see a link prompt. |
| Q13 | Subscribe to skill events | **No** | There is nothing to clean up, and they need ASK CLI deployment. |
| Q14 | Alarms | **Two `Errors` alarms within the free quota** | No paid alarms. |

## Consequences

- The bridge holds no user data at rest. Purge routes, retention jobs, backups and the in-cluster
  service disappear; revocation moves to the user's server, where it already works.
- The token format and the linking flow become a contract that Amazon stores tokens of: changing
  the format needs a new `vb` version and an overlap, as with any key.
- Codes are not strictly single use and the bridge cannot revoke a token; both limits are bounded
  and stated in the privacy text.
- Each new app costs a skill package, a binary, an OpenTofu instance and the owner's console steps,
  but no change to the core.
- No request logs means failures are diagnosed from typed outcomes, metrics and tests only.

## Amendments

- 2026-12-03: documents what the code on `main` already does, without changing a decision. The link
  state `s` carries `bb`, the SHA-256 of a browser binding cookie `__Host-vb_bind` that
  `POST /oauth/authorize` sets and `GET /oauth/callback` checks and clears (sections 5 and 6, steps
  4 and 6). The Worker moves the client's `Basic` credentials of `POST /oauth/token` into the header
  `X-VB-Client-Authorization` (section 6, step 7, and section 12). Both headers are part of the
  edge-to-function contract in `edge/README.md`.
- 2026-12-03, second note: the first real linking showed that Alexa's `state` is about 1,100
  characters. Section 5 now allows 2,048, the token parser 4,096 characters, and contract link.v1
  requires a server to accept a `state` of up to 4,096 characters on the connect flow
  (studylife accepts it since its connect DTO was raised to 4,096).
- 2026-12-04: two audit findings on steps 3 and 4. (M4) The link function's timeout was 5 s while
  step 3 can spend a key load (up to 4 s) and two probes (4.5 s each). The profile gains
  `timeouts.link_budget_ms` (StudyAtrium: 8.5 s; at least `server_call_ms`, at most 9 s), which bounds
  `POST /oauth/authorize` and `GET /oauth/callback` as a whole, so the function answers with its own
  error page; the link function's timeout is now 10 s, equal to the Worker's `upstream_timeout_ms`, which
  the function's own deadline beats. The token endpoint keeps its 4 s deadline (Amazon's 4.5 s) and the
  Worker's 4.3 s cap. (M5) `POST /oauth/authorize` is same-origin only: the Worker refuses a cross-site
  post with 403 and forwards the validated `Origin` and `Sec-Fetch-Site` values (`edge/README.md`,
  Headers), and the function checks the same rule again, so a foreign page cannot auto-submit an
  attacker's `state` with a victim's server address and make the bridge set the binding cookie in the
  victim's browser.
