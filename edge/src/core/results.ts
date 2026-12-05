// The Worker's own answers: a request that is not a call of the linking flow (plain http, an unknown
// path, a wrong method, too large, too many) and a function that cannot answer. They are plain and
// carry no request value. On the token route they are JSON, because that caller is Alexa's server:
// an error object in RFC 6749 section 5.2 form that it can read.

import { STRICT_TRANSPORT_SECURITY } from "./headers.js";
import type { RouteId } from "./routes.js";

export type RefusalKind =
  | "https_only"
  | "not_found"
  | "method_not_allowed"
  | "too_large"
  | "uri_too_long"
  | "unsupported_media_type"
  | "cross_site"
  | "rate_limited"
  | "unavailable";

const STATUS: Record<RefusalKind, number> = {
  https_only: 403,
  not_found: 404,
  method_not_allowed: 405,
  too_large: 413,
  uri_too_long: 414,
  unsupported_media_type: 415,
  cross_site: 403,
  rate_limited: 429,
  unavailable: 503,
};

const TEXT: Record<RefusalKind, string> = {
  https_only: "HTTPS is required.",
  not_found: "Not found.",
  method_not_allowed: "Method not allowed.",
  too_large: "The request is too large.",
  uri_too_long: "The request address is too long.",
  unsupported_media_type: "Unsupported content type.",
  cross_site: "The request does not come from this site.",
  rate_limited: "Too many requests. Try again in a minute.",
  unavailable: "The service is temporarily unavailable. Try again shortly.",
};

/** The `error` code a token caller reads, for the kinds that can reach the token route with a body. */
const TOKEN_ERROR: Partial<Record<RefusalKind, string>> = {
  too_large: "invalid_request",
  unsupported_media_type: "invalid_request",
  rate_limited: "temporarily_unavailable",
  unavailable: "temporarily_unavailable",
};

export interface Refusal {
  status: number;
  contentType: "text/plain; charset=utf-8" | "application/json" | null;
  body: string | null;
  headers: Record<string, string>;
}

/**
 * A refusal with a real HTTP status. `route` is the matched route, or null before one matched. The
 * unknown-path and wrong-method answers carry no body: they are not calls of the flow at all.
 */
export function refuse(
  kind: RefusalKind,
  route: RouteId | null = null,
  extraHeaders: Record<string, string> = {},
): Refusal {
  const status = STATUS[kind];
  if (kind === "https_only" || kind === "not_found" || kind === "method_not_allowed") {
    return { status, contentType: null, body: null, headers: extraHeaders };
  }
  const tokenError = route === "token" ? TOKEN_ERROR[kind] : undefined;
  if (tokenError !== undefined) {
    return {
      status,
      contentType: "application/json",
      body: JSON.stringify({ error: tokenError }),
      headers: extraHeaders,
    };
  }
  return { status, contentType: "text/plain; charset=utf-8", body: TEXT[kind], headers: extraHeaders };
}

/** `retryAfterSeconds` is the window of the limiter: the earliest a new window starts. */
export function rateLimited(route: RouteId, retryAfterSeconds: number): Refusal {
  return refuse("rate_limited", route, { "retry-after": String(retryAfterSeconds) });
}

export function toResponse(refusal: Refusal): Response {
  const headers = new Headers({
    "cache-control": "no-store",
    "x-content-type-options": "nosniff",
    "strict-transport-security": STRICT_TRANSPORT_SECURITY,
    ...refusal.headers,
  });
  if (refusal.contentType !== null) {
    headers.set("content-type", refusal.contentType);
  }
  return new Response(refusal.body, { status: refusal.status, headers });
}
