import { declaredLengthExceeds, readCapped } from "./body.js";
import { buildUpstreamHeaders, passedSetCookies, pickResponseHeaders, STRICT_TRANSPORT_SECURITY } from "./headers.js";
import { ipLimitKey, LIMIT_POLICY } from "./limits.js";
import type { Deps, RateLimiter, UpstreamResult } from "./ports.js";
import { rateLimited, refuse, toResponse } from "./results.js";
import type { Refusal } from "./results.js";
import { matchRoute } from "./routes.js";
import type { LimiterName, Route } from "./routes.js";
import { upstreamTarget } from "./target.js";
import { MAX_QUERY_CHARS } from "./types.js";
import type { AppConfig } from "./types.js";

const NO_BODY_STATUSES = new Set([101, 204, 205, 304]);

/**
 * The link function sets this on every answer it writes itself (`secureHeaders` in the Go HTTP
 * adapter), whatever the status. The platform cannot add it to its own answers, so it tells a
 * deliberate page (the address page with its error hint, the callback error page, "assistants are
 * turned off") from anything the platform or a stand-in produced. An answer without it is never
 * passed on: the Worker answers 503 itself. It is a signal only and is never forwarded.
 */
const FUNCTION_ORIGIN_HEADER = "x-vb-origin";
const FUNCTION_ORIGIN_VALUE = "link";

/**
 * Lambda sets `x-amzn-errortype` on answers the platform itself generates (a refused signature, a
 * throttle, a crashed function). Those texts are not the bridge's and must not reach a browser.
 */
const PLATFORM_ERROR_HEADER = "x-amzn-errortype";

async function withinLimit(limiter: RateLimiter, makeKey: () => Promise<string>): Promise<boolean | "unavailable"> {
  try {
    const { success } = await limiter.limit({ key: await makeKey() });
    return success;
  } catch {
    // The limiter (or the key hash it needs) is a safety control: when it cannot answer, the request
    // is not let through.
    return "unavailable";
  }
}

function timeoutFor(route: Route, config: AppConfig): number {
  return route.timeoutCapMs === null ? config.upstreamTimeoutMs : Math.min(route.timeoutCapMs, config.upstreamTimeoutMs);
}

/** Whether an upstream answer is the link function's own: marked by it and not a platform error. */
function isFunctionOwn(headers: Headers): boolean {
  return headers.get(FUNCTION_ORIGIN_HEADER) === FUNCTION_ORIGIN_VALUE && !headers.has(PLATFORM_ERROR_HEADER);
}

function functionAnswer(result: Extract<UpstreamResult, { kind: "response" }>, route: Route): Response | null {
  if (!isFunctionOwn(result.headers) || result.status < 200) {
    return null;
  }
  const headers = pickResponseHeaders(result.headers);
  headers.set("strict-transport-security", STRICT_TRANSPORT_SECURITY);
  // Nothing the function says is cached unless it says so itself; only the static assets do.
  if (!headers.has("cache-control") && route.id !== "static") {
    headers.set("cache-control", "no-store");
  }
  if (route.cookieOut) {
    for (const cookie of passedSetCookies(result.headers)) {
      headers.append("set-cookie", cookie);
    }
  }
  const body = NO_BODY_STATUSES.has(result.status) || result.body.length === 0 ? null : result.body;
  return new Response(body, { status: result.status, headers });
}

export function createHandler(config: AppConfig, deps: Deps): (request: Request) => Promise<Response> {
  async function forward(route: Route, path: string, url: URL, headers: Headers, body: Uint8Array | null): Promise<Response> {
    const result = await deps.upstream.send({
      region: config.region,
      origin: config.linkOrigin,
      target: upstreamTarget(route, path, url.searchParams),
      method: route.method,
      headers,
      body,
      timeoutMs: timeoutFor(route, config),
    });
    const answer = result.kind === "response" ? functionAnswer(result, route) : null;
    return answer ?? toResponse(refuse("unavailable", route.id));
  }

  async function health(): Promise<Response> {
    const [credential, result] = await Promise.all([
      deps.credentialFingerprint(),
      deps.upstream.send({
        region: config.region,
        origin: config.linkOrigin,
        target: "/healthz",
        method: "GET",
        headers: new Headers(),
        body: null,
        timeoutMs: config.upstreamTimeoutMs,
      }),
    ]);
    const ok =
      result.kind === "response" &&
      result.status >= 200 &&
      result.status < 300 &&
      isFunctionOwn(result.headers);
    // `credential` is the public fingerprint of the access key in use, so a key rotation can see which
    // key the Worker signs with. It carries no secret.
    return new Response(
      JSON.stringify({ status: ok ? "ok" : "down", credential, regions: { [config.region]: ok ? "ok" : "unavailable" } }),
      {
        status: ok ? 200 : 503,
        headers: {
          "content-type": "application/json",
          "cache-control": "no-store",
          "strict-transport-security": STRICT_TRANSPORT_SECURITY,
        },
      },
    );
  }

  async function limited(route: Route, request: Request): Promise<Refusal | null> {
    const name: LimiterName | null = route.limiter;
    if (name === null) {
      return null;
    }
    const verdict = await withinLimit(deps.limiters[name], () =>
      ipLimitKey(deps.keyHasher, name, deps.clientAddress(request)),
    );
    if (verdict === "unavailable") {
      return refuse("unavailable", route.id);
    }
    return verdict ? null : rateLimited(route.id, LIMIT_POLICY[name].periodSeconds);
  }

  return async (request: Request): Promise<Response> => {
    const url = new URL(request.url);
    if (url.protocol !== "https:") {
      return toResponse(refuse("https_only"));
    }

    const match = matchRoute(request.method, url.pathname);
    if (match.kind === "not_found") {
      return toResponse(refuse("not_found"));
    }
    if (match.kind === "method_not_allowed") {
      return toResponse(refuse("method_not_allowed", null, { allow: match.allow }));
    }
    const { route, path } = match;

    // Size first, before the limiter or a single body byte is read.
    if (route.forwardQuery && url.search.length > MAX_QUERY_CHARS) {
      return toResponse(refuse("uri_too_long", route.id));
    }
    if (declaredLengthExceeds(request.headers.get("content-length"), route.maxBodyBytes)) {
      return toResponse(refuse("too_large", route.id));
    }

    const refusal = await limited(route, request);
    if (refusal !== null) {
      return toResponse(refusal);
    }

    if (route.id === "health") {
      return health();
    }

    // The media type is checked before the body is read: a wrong one never costs a read.
    const built = buildUpstreamHeaders(route, request.headers, url.origin);
    if (!built.ok) {
      return toResponse(refuse(built.reason, route.id));
    }
    let body: Uint8Array | null = null;
    if (route.method === "POST") {
      const read = await readCapped(request.body, route.maxBodyBytes);
      if (!read.ok) {
        return toResponse(refuse("too_large", route.id));
      }
      body = read.bytes;
    }
    return forward(route, path, url, built.headers, body);
  };
}
