// The route allow-list (ADR 0001 section 12). Anything not listed here is answered by the Worker
// itself and never reaches the link function. Methods follow section 6.

import { TOKEN_TIMEOUT_CAP_MS } from "./types.js";

export type RouteId = "authorize_page" | "authorize_submit" | "callback" | "token" | "static" | "health";

/** Which rate limiting binding counts a route. Null: the route is not counted. */
export type LimiterName = "authorize" | "callback" | "token" | "static" | "health";

export interface Route {
  id: RouteId;
  method: "GET" | "POST";
  /** Largest request body accepted, in bytes. 0 means the request carries no body. */
  maxBodyBytes: number;
  /** Whether the query string reaches the function (authorize page and callback only). */
  forwardQuery: boolean;
  /** Whether a request body must be a form and is forwarded. */
  form: boolean;
  /** Whether the incoming `Authorization` header (Alexa's client credentials) moves to the function. */
  clientAuthorization: boolean;
  /** Whether the browser-binding cookie `__Host-vb_bind` is forwarded to the function (callback only). */
  cookieIn: boolean;
  /** Whether a `Set-Cookie` of the binding cookie may be passed back (authorize form and callback). */
  cookieOut: boolean;
  /** Whether the request must come from this site itself (the address form post): see `sameOriginHeaders`. */
  sameOriginOnly: boolean;
  /** Whether the route renders a page, so the normalised `Accept-Language` tag is passed on (not token, health, static). */
  pageLanguage: boolean;
  limiter: LimiterName | null;
  /** Lower deadline for this route in ms, or null for the configured default. */
  timeoutCapMs: number | null;
}

/**
 * Body caps (set here; the ADR names none):
 * - authorize form: 8 KiB. Hidden Alexa fields, a bounded `state`, a typed address.
 * - token form: 4 KiB. Code or refresh token, redirect URI, PKCE verifier (43 to 128 characters).
 */
export const BODY_CAPS = { authorize: 8 * 1024, token: 4 * 1024, none: 0 } as const;

const BASE = {
  forwardQuery: false,
  form: false,
  clientAuthorization: false,
  cookieIn: false,
  cookieOut: false,
  sameOriginOnly: false,
  pageLanguage: false,
  limiter: null,
  timeoutCapMs: null,
} as const;

const AUTHORIZE_PAGE: Route = {
  ...BASE,
  id: "authorize_page",
  method: "GET",
  maxBodyBytes: 0,
  forwardQuery: true,
  pageLanguage: true,
  limiter: "authorize",
};
const AUTHORIZE_SUBMIT: Route = {
  ...BASE,
  id: "authorize_submit",
  method: "POST",
  maxBodyBytes: BODY_CAPS.authorize,
  form: true,
  cookieOut: true,
  sameOriginOnly: true,
  pageLanguage: true,
  limiter: "authorize",
};
const CALLBACK: Route = {
  ...BASE,
  id: "callback",
  method: "GET",
  maxBodyBytes: 0,
  forwardQuery: true,
  cookieIn: true,
  cookieOut: true,
  pageLanguage: true,
  limiter: "callback",
};
const TOKEN: Route = {
  ...BASE,
  id: "token",
  method: "POST",
  maxBodyBytes: BODY_CAPS.token,
  form: true,
  clientAuthorization: true,
  limiter: "token",
  timeoutCapMs: TOKEN_TIMEOUT_CAP_MS,
};
const STATIC: Route = { ...BASE, id: "static", method: "GET", maxBodyBytes: 0, limiter: "static" };
const HEALTH: Route = { ...BASE, id: "health", method: "GET", maxBodyBytes: 0, limiter: "health" };

/** `/static/` followed by one to three plain segments, for the function's assets (today only `/static/style.css`; the prefix leaves room for more). */
const STATIC_PATH = /^\/static\/[A-Za-z0-9][A-Za-z0-9._-]{0,63}(?:\/[A-Za-z0-9][A-Za-z0-9._-]{0,63}){0,2}$/;

/** The exact paths the Worker answers, and the routes (one per method) behind each. */
const EXACT_PATHS: ReadonlyMap<string, readonly Route[]> = new Map([
  ["/oauth/authorize", [AUTHORIZE_PAGE, AUTHORIZE_SUBMIT]],
  ["/oauth/callback", [CALLBACK]],
  ["/oauth/token", [TOKEN]],
  ["/healthz", [HEALTH]],
]);

/** Prefix of the static assets; the Worker narrows it further with STATIC_PATH. */
export const STATIC_PREFIX = "/static/";

/** One entry of the public surface: a path (or, with `prefix`, a path prefix) and its methods. */
export interface SurfaceEntry {
  path: string;
  prefix: boolean;
  methods: readonly string[];
}

/**
 * Every path and method the Worker answers with anything but 404 or 405, derived from the route
 * table above. The WAF rule in docs/ops/cloudflare-setup.md is generated from this (core/waf.ts) and
 * a test fails when the document drifts.
 */
export function publicSurface(): SurfaceEntry[] {
  const entries: SurfaceEntry[] = [...EXACT_PATHS].map(([path, routes]) => ({
    path,
    prefix: false,
    methods: routes.map((route) => route.method),
  }));
  entries.push({ path: STATIC_PREFIX, prefix: true, methods: [STATIC.method] });
  return entries;
}

export type RouteMatch =
  | { kind: "match"; route: Route; path: string }
  | { kind: "not_found" }
  | { kind: "method_not_allowed"; allow: string };

/**
 * Decides what a request is. `pathname` comes from a parsed URL, so dot segments are already
 * resolved. A path that is not exactly one of the listed ones, a trailing slash included, is a 404;
 * the query string is never part of the decision.
 */
export function matchRoute(method: string, pathname: string): RouteMatch {
  const methods = EXACT_PATHS.get(pathname) ?? (STATIC_PATH.test(pathname) ? [STATIC] : null);
  if (methods === null) {
    return { kind: "not_found" };
  }
  const route = methods.find((candidate) => candidate.method === method);
  if (route === undefined) {
    return { kind: "method_not_allowed", allow: methods.map((candidate) => candidate.method).join(", ") };
  }
  return { kind: "match", route, path: pathname };
}
