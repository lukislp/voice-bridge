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

import { normalizeLanguage } from "./language.js";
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
 * HSTS for every answer of the Worker, the refusals and the function's pages alike. The function
 * and its URL are never seen by a browser, and the link pages are the only HTML, so the Worker is the
 * one place that can set it. No `preload` (a commitment that is hard to take back) and no
 * `includeSubDomains` (it would bind sibling hosts this Worker knows nothing about).
 */
export const STRICT_TRANSPORT_SECURITY = "max-age=31536000";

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

/** The browser-binding cookie against link hijacking. The only cookie that crosses the Worker. */
export const BINDING_COOKIE_NAME = "__Host-vb_bind";

/** Longest binding value accepted in either direction. */
export const MAX_BINDING_VALUE_LENGTH = 64;

const BINDING_VALUE = new RegExp(`^[A-Za-z0-9_-]{1,${String(MAX_BINDING_VALUE_LENGTH)}}$`);

/**
 * Takes the `__Host-vb_bind=<value>` pair out of an incoming `Cookie` header and returns the one-pair
 * header to forward, or null. Every other cookie is dropped. A value outside base64url or over 64
 * characters, or a repeated binding cookie, gives null (a repeated one is ambiguous).
 */
export function bindingCookieHeader(cookie: string | null): string | null {
  if (cookie === null || cookie.length > 8192) {
    return null;
  }
  const values: string[] = [];
  for (const part of cookie.split(";")) {
    const pair = part.trim();
    const eq = pair.indexOf("=");
    if (eq > 0 && pair.slice(0, eq) === BINDING_COOKIE_NAME) {
      values.push(pair.slice(eq + 1));
    }
  }
  const value = values[0];
  if (values.length !== 1 || value === undefined || !BINDING_VALUE.test(value)) {
    return null;
  }
  return `${BINDING_COOKIE_NAME}=${value}`;
}

/**
 * Whether one `Set-Cookie` value is the binding cookie exactly as the function sets it: the name
 * `__Host-vb_bind`, a base64url value (empty when the callback clears it), `Secure; HttpOnly;
 * SameSite=Lax; Path=/`, optionally `Max-Age` and `Expires`, and no `Domain` or any other attribute.
 */
export function isBindingSetCookie(value: string): boolean {
  const [first, ...attributes] = value.split(";").map((part) => part.trim());
  const eq = (first ?? "").indexOf("=");
  if (first === undefined || eq < 0 || first.slice(0, eq) !== BINDING_COOKIE_NAME) {
    return false;
  }
  const cookieValue = first.slice(eq + 1);
  if (cookieValue !== "" && !BINDING_VALUE.test(cookieValue)) {
    return false;
  }
  const seen = new Set<string>();
  for (const attribute of attributes) {
    const lower = attribute.toLowerCase();
    const name = lower.split("=")[0] ?? "";
    const known =
      lower === "secure" ||
      lower === "httponly" ||
      lower === "samesite=lax" ||
      lower === "path=/" ||
      /^max-age=\d{1,10}$/.test(lower) ||
      (name === "expires" && lower.length > 8 && lower.length < 64);
    if (!known || seen.has(name)) {
      return false;
    }
    seen.add(name);
  }
  return ["secure", "httponly", "samesite", "path"].every((required) => seen.has(required));
}

/** The `Set-Cookie` values to pass back: the binding cookie only, every other cookie dropped. */
export function passedSetCookies(source: Headers): string[] {
  // `Headers.get` would merge several cookies into one string; `getSetCookie` keeps them apart.
  const values = typeof source.getSetCookie === "function" ? source.getSetCookie() : [];
  return values.filter(isBindingSetCookie);
}

/**
 * The `Origin` and `Sec-Fetch-Site` headers of the address form post, validated against the origin the
 * request itself arrived at (`ownOrigin`, the public link host). A browser sends `Origin` on every POST,
 * so a present `Origin` must equal `ownOrigin` exactly; only without one does `Sec-Fetch-Site: same-origin`
 * count. Returns the header values to forward (only an exact match is ever forwarded, never the client's
 * own string) or null when the post is cross-site or carries no proof at all. The link function checks the
 * same rule again (internal/core `SameOriginSubmit`): a request that skipped the Worker is refused there.
 */
export function sameOriginHeaders(incoming: Headers, ownOrigin: string): { origin?: string; secFetchSite?: string } | null {
  const origin = incoming.get("origin");
  const site = incoming.get("sec-fetch-site");
  if (origin !== null) {
    return origin === ownOrigin ? { origin: ownOrigin, ...(site === "same-origin" ? { secFetchSite: "same-origin" } : {}) } : null;
  }
  return site === "same-origin" ? { secFetchSite: "same-origin" } : null;
}

export type UpstreamHeaders =
  | { ok: true; headers: Headers }
  | { ok: false; reason: "unsupported_media_type" | "cross_site" };

/**
 * The headers of the request to the function, before signing: `content-type` for a form route and,
 * on the token route, the moved client credentials, on the page routes the normalised language tag
 * (never the raw header) and on the callback the binding cookie, and on the address form post the validated same-origin proof (`Origin`
 * equal to this site, `Sec-Fetch-Site: same-origin`). Nothing else, no address, no user agent.
 */
export function buildUpstreamHeaders(route: Route, incoming: Headers, ownOrigin: string): UpstreamHeaders {
  const headers = new Headers();
  if (route.sameOriginOnly) {
    const proof = sameOriginHeaders(incoming, ownOrigin);
    if (proof === null) {
      return { ok: false, reason: "cross_site" };
    }
    if (proof.origin !== undefined) {
      headers.set("origin", proof.origin);
    }
    if (proof.secFetchSite !== undefined) {
      headers.set("sec-fetch-site", proof.secFetchSite);
    }
  }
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
  if (route.cookieIn) {
    const bound = bindingCookieHeader(incoming.get("cookie"));
    if (bound !== null) {
      headers.set("cookie", bound);
    }
  }
  if (route.pageLanguage) {
    const language = normalizeLanguage(incoming.get("accept-language"));
    if (language !== null) {
      headers.set("accept-language", language);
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
