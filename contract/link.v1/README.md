# link.v1

What a server must offer so that a voice-bridge skill can link to it and call it. **Status: v1.** The
source is [ADR 0001](../../docs/adr/0001-voice-bridge-architecture-and-contract.md) (accepted
2026-12-02); where this text and the ADR disagree, the ADR wins. The details the ADR left to phase 1
are settled here, against the bridge's code (`internal/core/linkv1.go`, `internal/linking`,
`skills/studyatrium`) and the StudyAtrium server (`lukislp/studyatrium`, PR 685). Section 12 lists how
each point was settled.

The words MUST, MUST NOT and MAY are meant in the sense of RFC 2119.

The first server that implements this contract is StudyAtrium (`lukislp/studyatrium`). The contract is
written for any server: the StudyAtrium values are given as the example, and a skill of another app
would name its own client id and paths in its profile (ADR 0001, section 3).

Licence: Apache-2.0 (see [`REUSE.toml`](../../REUSE.toml)), so any server can embed this contract. The
rest of the repository is AGPL-3.0-only.

## 1. Purpose and scope

A voice assistant calls one backend per skill, and that backend belongs to the skill's publisher. A
self-hosted server cannot be reached by its users' assistant on its own. The bridge answers the
assistant, lets each user link the skill to their own server, and forwards each request to that
server (ADR 0001, Context).

This contract covers the **server side** of that arrangement:

- the discovery and version endpoint, including the server's time zone (section 3);
- the built-in OAuth client the bridge links with, and how a server reports it (section 4);
- the connect and assertion-exchange steps that end with an API key for the bridge (section 5);
- `whoami`, which tells the bridge whether a key still works (section 6);
- the API calls the StudyAtrium skill makes with that key (section 7).

It does **not** cover the other two sides of the flow: the OAuth endpoints the bridge offers to
Alexa (`/oauth/authorize`, `/oauth/callback`, `/oauth/token`), and the Alexa request model. Those are
the bridge's own and are described in ADR 0001, sections 6 and 8. The format of the access and
refresh tokens is private to the bridge: a server never sees a token, only the API key and the origin
inside it (ADR 0001, section 5).

The server holds nothing for the bridge. The bridge stores nothing (ADR 0001, section 10); revoking
access happens on the server, by revoking the API key.

## 2. Versioning

The contract is named `link.v1`. It has no version negotiation on the wire in this draft: a server
that implements `link.v1` offers the endpoints below, and the bridge refuses a server that does not
(section 4, probe step 2).

Rules:

1. A change that a bridge or a server of an earlier state of this contract would notice (a new
   required member, a changed meaning, a removed endpoint) is a **new version**, `link.v2`, in a
   directory of its own. `link.v1` is not edited in a way that breaks a conforming implementation
   once it is frozen.
2. A server does not announce which contract version it implements: no member of the version answer
   carries one, and the bridge reads none. The presence of the built-in client (section 4.1) is the
   only signal. A future `link.v2` that needs a signal adds it then.

The remaining check of ADR 0001, section 19 (maximum token length at the first real linking)
concerns the bridge's private tokens, not what a server offers. If it ever forces a change, the
change is on the bridge side and does not touch this contract.

## 3. Discovery and version

`GET /api/system/version`

An unauthenticated `GET` on the server's origin. The bridge uses it twice: to prove that a
StudyAtrium server answers at the typed address (probe step 1 in section 4) and to read the server's
time zone (at linking, and at every refresh of the bridge's access token, ADR 0001, sections 6 and 9.3).

Answer: `200` with a single JSON object (nothing after it) in camelCase. The bridge ignores other
members:

| Member | Type | Meaning |
| --- | --- | --- |
| `version` | string | The server's version, 1 to 128 characters. Required: its presence proves that a server of this contract answers. Otherwise informational. |
| `timeZone` | string or `null` | The IANA time zone id of the server (for example `Europe/Berlin`). Optional. |

`timeZone` is the zone of the server's naive local timestamps. StudyAtrium assumes one time zone per
server (ADR 0001, section 9.3), and the bridge computes every window ("today", "this week") in that
zone. The bridge loads the zone from the embedded time zone database, so a server MUST report an id
that database knows.

A server that does not report `timeZone` (absent, `null`, not a string, or not a well-formed zone
name) is not refused: the bridge drops the value and uses its profile's `default_time_zone`
(`Europe/Berlin` for StudyAtrium) for that server. StudyAtrium reports `null` when the host's zone
has no IANA id.

Errors: any status other than `200`, a redirect, or a body that is not the object above (or has no
non-empty `version`) makes the probe fail ("not a StudyAtrium server" or "not reachable", section 4).
At a refresh, a failed version call keeps the time zone of the old token. The bridge never follows a
redirect.

## 4. OAuth client

The bridge links with an OAuth client that is **built into the server**, pre-approved, and not
configuration. For StudyAtrium:

| Item | Value |
| --- | --- |
| Client id | `studyatrium-alexa` (ADR 0001, decision Q6) |
| Redirect URI | `https://voice.studyatrium.app/oauth/callback`, exact match only (ADR 0001, section 14) |
| PKCE | Mandatory, `S256` only (section 5) |
| Scopes | Read the course catalog, live timer state, session history, course goals, study programs and the metrics summary; search notes; create notes (ADR 0001, section 14). The scopes are fixed by the server's client; the bridge sends none. |

The client id of another app is its own profile value (`server.client_id`). The redirect URI is the
callback of the bridge instance's link host (`https://<link host>/oauth/callback`).

### 4.1 Client info

`GET /api/auth/oauth-clients/{client_id}`

Used by the bridge's address check, after the version probe (ADR 0001, section 6, step 3), to learn
that the built-in client exists and is enabled. The bridge reads **only the status**, never the body:

| Status | Reading by the bridge |
| --- | --- |
| `200` | The client exists and is enabled. |
| `404` | Voice assistants are switched off on this server (section 10). |
| `401`, `403` | Read the same way as `404`: the client is not offered to this caller. A server of this contract answers `404`; the bridge is tolerant of the other two. |
| any other status | "Not a StudyAtrium server". |

The bridge calls the endpoint before any user has signed in, so a server MUST answer an
unauthenticated call for the built-in client with `200` or `404`. One path serves both the consent
page and the bridge's probe. StudyAtrium makes the info of a **built-in** client public (it is the
same for every server and names no user); the info of a registered client still needs a session.
Its body is the consent info of the client (`name`, `description`, `requestedScopes`, ...), which the
consent page uses and the bridge ignores.

### 4.2 Switch

The built-in client exists only while the server's switch `Alexa__Enabled` is `true`. It is `true`
by default on every StudyAtrium server (ADR 0001, sections 1 and 14). Section 10 says what a server
does when it is `false`.

### 4.3 Several keys per link

For this client, a new connect **adds** an API key; it never revokes the key of an earlier link
(ADR 0001, sections 1 and 14). Reason: a user may link several Amazon accounts, and Amazon asks that
the number of linked clients is not limited. Every key is listed on the server (in StudyAtrium:
Connected services) with its creation date and can be revoked one by one.

This differs from the other dynamic OAuth clients of the StudyAtrium server, where re-consenting
supersedes the previous key. StudyAtrium implements it for the built-in client (`lukislp/studyatrium`,
PR 685): the key row is written only when the assertion is redeemed at the exchange.

## 5. Connect and exchange

The bridge sends the user's browser to the server, and later calls the server directly. This is the
generic connect flow of the StudyAtrium server, with the built-in client of section 4.

```text
bridge ── 303 ──▶ browser ──▶ server   GET  /connect/client/{client_id}   sign-in, consent
server ── 302 ──▶ browser ──▶ bridge   GET  <redirect_uri>?assertion=…&state=…
bridge ───────────────────▶ server     POST /api/auth/assertion-exchange  → user id and API key
```

### 5.1 Connect

`GET /connect/client/{client_id}?redirect_uri=<uri>&state=<state>&code_challenge=<c>&code_challenge_method=S256`

A page of the server that the user opens in a browser (the Alexa app's in-app browser has been
shown to work, including passkey sign-in; ADR 0001, section 1). It signs the user in on **their own**
server (passkey or password) and asks consent for the client's scopes.

| Parameter | Meaning |
| --- | --- |
| `redirect_uri` | MUST equal one of the client's registered redirect URIs exactly (section 4). |
| `state` | Opaque to the server; returned unchanged. Up to 4,096 characters: the bridge seals the assistant's own state into it, and Alexa's alone is about 1,100 characters. A server must accept and return the full length. |
| `code_challenge` | `base64url(SHA-256(code_verifier))`, without padding. |
| `code_challenge_method` | `S256`. Any other value, or none, is refused: PKCE is mandatory for this client. |

On approval the server issues a single-use **assertion** bound to the client and to the PKCE
challenge, and redirects (`302`) the browser to

```text
<redirect_uri>?assertion=<assertion>&state=<state>
```

On refusal it redirects to the same `redirect_uri` with `error=access_denied` and the `state`. The
bridge passes that on to Alexa as `error=access_denied` (ADR 0001, section 6, steps 5 and 6).

The bridge builds the `state` and the verifier itself. The verifier is derived from a nonce inside
the bridge's sealed `state` and is never sent to the browser (ADR 0001, section 5). The server does
not see the bridge's browser binding cookie (`__Host-vb_bind`); it is set on the bridge's own host
and is not part of this contract.

In StudyAtrium the connect page's consent step posts to `POST /api/auth/connect` (session
required; the body repeats `clientId`, `redirectUri`, `state`, the PKCE pair and the scope list the
page showed) and redirects the browser to the `redirectTo` it returns. That call is between the
server's own page and the server; the bridge never makes it.

### 5.2 Exchange

`POST /api/auth/assertion-exchange`

Called by the bridge, server to server, after the redirect. Unauthenticated: the assertion and the
PKCE verifier are the only credentials.

Request, a JSON object (`Content-Type: application/json`, camelCase member names):

| Member | Type | Meaning |
| --- | --- | --- |
| `clientId` | string | The client id of section 4. |
| `assertion` | string | The assertion from the redirect (1 to 4,096 printable ASCII characters). |
| `codeVerifier` | string | The PKCE verifier, 43 characters of `base64url`, matching the `code_challenge` of the connect step. |

Answer: `200` with a JSON object. The bridge ignores other members:

| Member | Type | Meaning |
| --- | --- | --- |
| `userId` | integer | The user's id on this server. The bridge also accepts a non-empty printable string and rejects zero and negative numbers. |
| `apiKey` | string | A new API key for this user and this client, bound to the client's scopes (printable ASCII, bounded length). |

Any status other than `200`, or an answer that does not have both members, makes linking fail with an
error page and a retry link.

Rules for the server:

1. The assertion MUST be single use, short lived, and bound to the client and the PKCE challenge. The
   verifier MUST match.
2. A wrong, expired, used or mismatched assertion answers `401`, without saying which.
3. The key is returned only here. The server keeps only a hash of it.
4. Per section 4.3, creating this key does not revoke the user's other keys of this client.

The bridge puts the key, the server's origin and the user id into a sealed token that Amazon stores.
The bridge never stores the key itself (ADR 0001, section 4).

## 6. Whoami

`GET /api/auth/whoami`, header `X-Api-Key: <key>`

Used by the bridge when Alexa refreshes its token (ADR 0001, section 6, step 8), in parallel with the
version call and within a joint budget of 2.5 seconds. It answers one question: does this key still
work?

| Answer | Meaning for the bridge |
| --- | --- |
| `200` | The key is valid. The bridge issues new tokens. |
| `401` or `403` | The key was revoked (or refused). The bridge answers `invalid_grant`, which ends the link. |
| Timeout, network failure, `5xx` | The bridge still issues new tokens and carries over the old time zone: an unreachable server must not end a link (ADR 0001, decision Q4). |

The bridge reads **only the status**, never the body of a `200`, and sends the key in the header named
by the profile's `server.api_key_header` (`X-Api-Key`). The StudyAtrium server answers a `200` with the
user id and the credential kind (`userId`, `credential`). A client's key reaches this endpoint
without being listed in its scopes: StudyAtrium grants `whoami` to every client.

A server MUST answer `401` or `403` only when the key is revoked or invalid, never for an outage:
the bridge ends the link on those two statuses.

## 7. API calls of the skill

Every call carries the header `X-Api-Key: <key>` and goes to the origin inside the bridge's access
token (ADR 0001, section 9.1). Paths are relative to that origin. The StudyAtrium skill makes
exactly these calls:

| Intent | Slots | Server call(s) |
| --- | --- | --- |
| `LaunchRequest`, `TestIntent` | none | none |
| `CoursesIntent` | none | `GET /api/metrics/summary` (`currentSemester`); a server without that field: `GET /api/courses` |
| `TimerStatusIntent` | none | `GET /api/timerstate` (read only) |
| `StudyTimeIntent` | `TimePeriod` (today, yesterday, this week, last week, this month, last month) | today, this week, this month, last week: `GET /api/metrics/summary`; yesterday, last month: `GET /api/metrics/summary?now=<last second of yesterday or of the previous month>`; today and yesterday on a server without `hours.today`: then `GET /api/sessions/history?days=<1 or 2>&onlyCompleted=false` and, when a session of that day counts, `GET /api/courses` |
| `RecentSessionsIntent` | none | `GET /api/sessions/history?days=7` |
| `NextSessionIntent` | none | `GET /api/sessions?from=<now, rounded up to the next second>&limit=1` |
| `CourseGoalsIntent` | none | `GET /api/coursegoals` |
| `StudyProgramsIntent` | none | `GET /api/studyprograms` |
| `ProgramProgressIntent` | `ProgramName` (optional) | with a name: `GET /api/studyprograms`, then `GET /api/metrics/summary?program=<id>` (no parameter for a program the list gives without an id, an older server's built-in program; `program=0` is not used, it resolves to no program since StudyAtrium 5.0.0); without one: `GET /api/metrics/summary` (the active program) |
| `SearchNotesIntent` | `SearchQuery` | `GET /api/notes/search?q=<query>&limit=5&content=false` |
| `NotesOverviewIntent` | none | `GET /api/notes?limit=0`; an empty answer without `X-Total-Count`: then `GET /api/notes` |
| `CreateNoteIntent` | `NoteContent` | `POST /api/notes` (the only write) |
| `AMAZON.HelpIntent`, `AMAZON.FallbackIntent`, `AMAZON.CancelIntent`, `AMAZON.StopIntent`, `AMAZON.NavigateHomeIntent`, `AMAZON.YesIntent`, `AMAZON.NoIntent`, `SessionEndedRequest` | none | none (they also work without a link) |

There is no delete, no edit and no timer start or stop. The key's scopes (section 4) MUST allow
exactly these calls; a call outside the scopes answers `403`.

**List limits.** The note and session lists are unbounded on the server, and the bridge reads at most
256 KiB of an answer (section 8), so the three list calls ask for small answers with StudyAtrium's
opt-in list parameters (from the StudyAtrium release with lukislp/studyatrium#718): `limit=N` keeps the
first N elements and adds the header `X-Total-Count` with the number that matched before the limit
(`limit=0`: only the count),
`content=false` leaves each note's `content` empty, `from=` keeps the sessions that start at or after
that naive local time, in start order. The parameters need no scope of their own. A server without
them ignores them and sends the whole list: the skill then counts the array and finds the next
session itself, as before. If that whole list is over 256 KiB, the skill says that the server sent
more than it reads and that an update of StudyAtrium fixes it, not that the server is unreachable.

An answer without `X-Total-Count` may also come from a new server behind a proxy that dropped the
header, so the skill never turns a list the limit may have cut into a count: an empty answer to
`GET /api/notes?limit=0` is followed by one `GET /api/notes` without parameters, which is counted;
a search answer of exactly five hits is spoken as "at least five". Fewer hits than the limit, more
than the limit, or a non-empty answer to `limit=0` are a whole list and counted as they are.

The request and response bodies of these endpoints are those of the StudyAtrium server's existing
API; this contract does not restate them and does not version them. It records only what the skill
reads, so a server of another app knows what it has to provide. Every answer is JSON in camelCase,
and a call is a failure unless its status is in the 200 range and the body decodes as the expected
array or object (a list endpoint answers an array; elements that are not objects are skipped):

| Call | Members the skill reads |
| --- | --- |
| `GET /api/courses` | the number of elements without `archivedAt` set (the program's modules, on a server without `currentSemester`); `id` (the active program's courses for a day's study time) |
| `GET /api/timerstate` | `isRunning`, `isBreak` |
| `GET /api/sessions/history`, `GET /api/sessions` | `startTime`, `endTime` (history only), `courseName` (optional); for a day's study time also `courseId`, `isCompleted`; times are the server's naive local times |
| `GET /api/coursegoals` | `completedAt` |
| `GET /api/studyprograms` | `id` (always set since StudyAtrium 5.0.0, which has no built-in program; absent only for an older server's built-in program), `name` |
| `GET /api/metrics/summary(?program=)` | `ects.earned`, `ects.total`, `program.name` |
| `GET /api/metrics/summary(?now=)` | `hours.today` (optional: absent on older servers, then the skill counts the day), `hours.week`, `hours.month`, `weeklyReport.hours` (studied hours of the active program; another missing number is a failure); `currentSemester` (`null`, or `number` and `courseCount`; absent on older servers) |
| `GET /api/notes/search?q=&limit=&content=`, `GET /api/notes?limit=` | the header `X-Total-Count` (a count of at least the number of elements; anything else is a failure), else the number of elements (see "List limits" for an answer without the header); `title` of the first five hits of a search |
| `POST /api/notes` | request `{"title": <string>, "content": <string>}`; the body of the answer is not read |

How the bridge reads the answers (ADR 0001, section 9.3):

| Server answer | Spoken result |
| --- | --- |
| `401` | A `LinkAccount` card: the user links again. |
| `403` | A hint to check the skill's permissions on the server (a missing scope). |
| Timeout (4.5 s per call) or `5xx` | "Your server is not reachable right now." |
| An answer over 256 KiB | "Your server answered, but with more data than I can read out; updating StudyAtrium should fix this." |

The request budget of a whole skill answer is 6 seconds. A server SHOULD answer within 3 seconds, so the
bridge has headroom; the bridge waits up to 4.5 seconds for one call (`timeouts.server_call_ms` of the
bridge's profile). Linking (the address check and the assertion exchange together) has a budget of 8.5
seconds (`timeouts.link_budget_ms`).

## 8. Errors

Summary of the statuses the bridge relies on, by endpoint:

| Endpoint | Status | Reading by the bridge |
| --- | --- | --- |
| `GET /api/system/version` | not `200`, redirect, other body | "Not reachable" or "not a StudyAtrium server" at linking; at refresh the old time zone is kept. |
| `GET /api/auth/oauth-clients/{client_id}` | `200` | The client exists and is enabled. |
| `GET /api/auth/oauth-clients/{client_id}` | `404` (also `401`, `403`) | Voice assistants are switched off on this server. |
| `GET /api/auth/oauth-clients/{client_id}` | other | "Not a StudyAtrium server". |
| `GET /connect/client/{client_id}` | `error=access_denied` in the redirect | The user refused; passed on to Alexa. |
| `POST /api/auth/assertion-exchange` | `401` | The assertion is not valid. Linking fails with an error page and a retry link. |
| `POST /api/auth/assertion-exchange` | timeout, `5xx` | Linking fails with an error page and a retry link. |
| `GET /api/auth/whoami` | `401`, `403` | The key is revoked; `invalid_grant`, the link ends. |
| `GET /api/auth/whoami` | timeout, `5xx` | New tokens are issued anyway. |
| API calls of section 7 | `401`, `403`, timeout, `5xx` | As the table of section 7. |

The bridge never follows a redirect from the server (a `3xx` is a failure), and caps what it reads: 4
KiB for the probes (version and client info), 256 KiB for API calls (ADR 0001, section 7).

The bridge reads only the status in the table above. The bodies of error answers and any problem-code
vocabulary are not part of this contract. (StudyAtrium's connect page uses problem codes of its own,
for instance `client-not-approved`; the bridge never sees them.)

## 9. Security requirements

The bridge makes outgoing calls from AWS to an address a user typed, so a server and its address
have to meet these rules (ADR 0001, section 7). The bridge enforces them on every connection, not
only at linking.

**Transport.**

1. HTTPS only. TLS 1.2 or newer, with a certificate that chains to the system root store and matches
   the host. SNI is the host.
2. **Port 443 only** (ADR 0001, decision Q2). A server on another port cannot be linked. The profile
   field `server.ports` can widen this later; it does not in `link.v1`.
3. The bridge uses no proxy and follows no redirect.

**Address.** The user types an address; the bridge normalises it (adds `https://`, lower-cases the
host, strips one trailing dot) and keeps the **origin only**: a path other than `/`, a query or a
fragment is refused. The bridge refuses:

- any scheme other than `https`, and user info (`user@host`);
- a port outside the allowed set (443);
- an IP literal, v4 or v6;
- a host that is not ASCII letters, digits, hyphens and dots (punycode `xn--…` is accepted, Unicode
  input is refused with a hint);
- fewer than two labels, a label over 63 or a host over 253 characters;
- the suffixes `localhost`, `local`, `internal`, `lan`, `home.arpa`, `test`, `example`, `invalid`,
  `onion` and `alt`;
- a host on the profile's `deny` list or, when its `allow` list is set, not on it;
- an origin longer than the profile's cap (200 characters for StudyAtrium).

**Resolution.** Every A and AAAA address of the host MUST be public. The bridge refuses unspecified,
loopback, private (RFC 1918), shared (100.64.0.0/10), link-local (including 169.254.0.0/16 and
fe80::/10), unique local (fc00::/7), multicast, broadcast, documentation and benchmarking ranges,
0.0.0.0/8 and 240.0.0.0/4, and IPv4 addresses embedded in IPv4-mapped, NAT64, 6to4 and Teredo IPv6
addresses. One refused address refuses the host. The check runs again at connect time, so a DNS
change to a private address stops working.

A server that wants to be linked therefore needs a public name, a publicly trusted certificate, and
to be reachable on port 443 from the public internet. The bridge makes the calls from AWS addresses
(ADR 0001, section 10.1).

**Credentials.**

1. The API key travels only in the `X-Api-Key` header, over TLS, to the origin it was issued for.
2. A server MUST NOT accept the assertion without the PKCE verifier, and MUST bind the assertion to
   the client (section 5.2).
3. The `redirect_uri` match is exact: no wildcard, no prefix (section 5.1).

## 10. `Alexa__Enabled=false`

`Alexa__Enabled` is the operator's switch on the server (default `true`, section 4.2). When it is
`false` (ADR 0001, section 14 and decision Q12):

1. `GET /api/auth/oauth-clients/studyatrium-alexa` answers `404`. The bridge's address check then
   tells the user that voice assistants are switched off on this server and to ask its operator.
2. The connect flow (`GET /connect/client/studyatrium-alexa`) refuses the client.
3. **Existing keys of the client are refused** with `401`: "off" means off. The user sees a link
   prompt (a `LinkAccount` card) on the next request, and the next refresh gets `invalid_grant`
   through `whoami`.

A key is **refused, not deleted**: its row stays, the user can still list and revoke it, and it works
again when the switch is turned back on. The bridge does not wait for that: its next refresh calls
`whoami`, gets the `401` and ends the link with `invalid_grant`, so a link the bridge refreshed while
the switch was off must be made again. A server of this contract MAY choose either way for its keys;
the bridge only relies on the `401`.

## 11. Privacy notes

As far as the ADR states them (ADR 0001, section 10):

- The server sees calls from AWS addresses, with the API key, and the bridge's link host as the
  redirect target. It keeps its own data and one key per link.
- The bridge stores nothing: no database, no file, no backup, no log. The tokens that make a link
  work are held by Amazon, encrypted so that Amazon cannot read the key or the server address.
- The server's answers (study data) pass through AWS Lambda in `eu-west-1` and Amazon sees the voice,
  the transcript, the intent and slot values (including note text and search terms) and the
  bridge's spoken answers. Neither keeps the study data.
- **Revocation lives on the server.** A user who wants to cut a link revokes the key there (in
  StudyAtrium: Connected services). Unlinking in the Alexa app deletes the tokens on Amazon's side,
  but the key on the server stays until the user revokes it. A server MUST let the user list and
  revoke each key of this client (section 4.3).
- A server operator can switch the whole feature off (section 10).

## 12. Points left to phase 1, and how they were settled

The ADR left these seven points open. Each is settled against the bridge's code and the StudyAtrium
server; none changes a decision of the ADR.

| # | Point | Settled | Section |
| --- | --- | --- | --- |
| 1 | How a server announces the contract version it implements. | It does not; the built-in client's presence is the signal. | 2 |
| 2 | JSON member names and letter case of the version answer. | `version` (required) and `timeZone` (optional), camelCase. | 3 |
| 3 | Body of the client-info answer; one path for consent page and probe. | The bridge reads only the status; one path serves both, public for a built-in client. | 4.1 |
| 4 | Member names of the exchange request and response. | `clientId`, `assertion`, `codeVerifier`; `userId`, `apiKey`; camelCase. | 5.2 |
| 5 | Whether the API bodies are written down here or referenced. | Referenced to the server's own API; the members the skill reads are listed. | 7 |
| 6 | Bodies and problem codes of error answers. | Not part of the contract; the bridge reads only the status. | 8 |
| 7 | Whether a key is deleted or only refused while `Alexa__Enabled` is `false`. | Refused, the row stays; the bridge relies only on the `401`. | 10 |

## Server implementation

What a server needs for this contract, per ADR 0001, section 14. StudyAtrium has all of it
(`lukislp/studyatrium`, PR 685):

- The `Alexa__Enabled` option (default `true`) and the built-in client `studyatrium-alexa`.
- Several keys per link for this client, listed and revocable one by one.
- `timeZone` in `GET /api/system/version`.
- A flag `alexa` in `GET /api/system/capabilities`, so that clients can show or hide the Alexa entry.
- The `404`, the refused connect and the `401` for existing keys of section 10.
