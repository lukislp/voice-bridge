// Header policy. A header reaches the link function only if this file builds it; nothing is copied
// from the client by name. New identifying headers that a proxy or the platform invents tomorrow
// are therefore dropped by default, and a client can never supply a header the function trusts.
//
// The function URL needs the HTTP `Authorization` header for the SigV4 signature, but Alexa sends
// its client credentials (HTTP Basic) in the same header at /oauth/token. The Worker moves the
// client's value into `X-VB-Client-Authorization` and the signature takes the real header. This
// name is a contract point with the link function (edge/README.md, "Headers"): the ADR does not
// name one. Because the function URL accepts calls only from the Worker's IAM user, a header the
// Worker sets is trustworthy to the function; because the Worker builds the header list from
// scratch, a client-supplied copy of the name is never forwarded.

import type { Route } from "./routes.js";

export const CLIENT_AUTHORIZATION_HEADER = "x-vb-client-authorization";

/** Longest `Authorization` value moved on. Basic credentials of the skill are about 100 characters. */
export const MAX_CLIENT_AUTHORIZATION_LENGTH = 2048;

/** The only request body type of the linking endpoints. */
export const FORM_CONTENT_TYPE = "application/x-www-form-urlencoded";

/** Response headers handed back to the caller. Everything else the function sends is dropped. */
export const RESPONSE_HEADER_ALLOWLIST: readonly string[] = [
  "content-type",
  "cache-control",
  "pragma",
  "location",
  "retry-after",
  "www-authenticate",
  "content-security-policy",
  "referrer-policy",
  "x-content-type-options",
  "x-frame-options",
  "permissions-policy",
  "content-language",
];

/**
 * `application/x-www-form-urlencoded`, optionally with `charset=utf-8`, any letter case. Returns the
 * plain type to forward, or null for anything else (a missing type included).
 */
export function normalizeFormContentType(value: string | null): string | null {
  if (value === null) {
    return null;
  }
  return /^application\/x-www-form-urlencoded\s*(?:;\s*charset\s*=\s*"?utf-8"?\s*)?$/i.test(value.trim())
    ? FORM_CONTENT_TYPE
    : null;
}

/** Only HTTP Basic credentials are moved on: the one scheme the skill's token endpoint uses. */
export function clientAuthorizationValue(value: string | null): string | null {
  if (value === null || value.length > MAX_CLIENT_AUTHORIZATION_LENGTH) {
    return null;
  }
  return /^Basic [A-Za-z0-9+/_-]+={0,2}$/i.test(value) ? value : null;
}

export type UpstreamHeaders = { ok: true; headers: Headers } | { ok: false; reason: "unsupported_media_type" };

/**
 * The headers of the request to the function, before signing: `content-type` for a form route and,
 * on the token route, the moved client credentials. Nothing else, no address, no user agent.
 */
export function buildUpstreamHeaders(route: Route, incoming: Headers): UpstreamHeaders {
  const headers = new Headers();
  if (route.form) {
    const type = normalizeFormContentType(incoming.get("content-type"));
    if (type === null) {
      return { ok: false, reason: "unsupported_media_type" };
    }
    headers.set("content-type", type);
  }
  if (route.clientAuthorization) {
    const moved = clientAuthorizationValue(incoming.get("authorization"));
    if (moved !== null) {
      headers.set(CLIENT_AUTHORIZATION_HEADER, moved);
    }
  }
  return { ok: true, headers };
}

export function pickResponseHeaders(source: Headers): Headers {
  const result = new Headers();
  for (const name of RESPONSE_HEADER_ALLOWLIST) {
    const value = source.get(name);
    if (value !== null) {
      result.set(name, value);
    }
  }
  return result;
}
