// Test helpers. Every key here is generated inside the test run and protects nothing (test only).

import { createCredentialFingerprint } from "../src/adapters/fingerprint.js";
import { createKeyHasher } from "../src/adapters/keyed-hash.js";
import { parseConfig } from "../src/core/config.js";
import { createHandler } from "../src/core/handler.js";
import type { Deps, Limiters, RateLimiter, Upstream, UpstreamRequest, UpstreamResult } from "../src/core/ports.js";
import type { LimiterName } from "../src/core/routes.js";
import type { AppConfig } from "../src/core/types.js";

/** Test-only secret of the rate limit key hash. It protects nothing. */
export const TEST_HASH_SECRET = "test-only-rate-limit-secret-0123456789";
export const testHasher = createKeyHasher(TEST_HASH_SECRET);

/** Test-only access key id and secret. They are made up and open nothing. */
export const TEST_ACCESS_KEY_ID = "AKIDEXAMPLE0000000";
export const TEST_SECRET_ACCESS_KEY = "test-only-secret-not-a-real-key";
export const testFingerprint = createCredentialFingerprint(TEST_ACCESS_KEY_ID);

export const HOST = "voice.example.test";
export const LINK_ORIGIN = "https://exampleexampleexample.lambda-url.eu-west-1.on.aws";

export function rawConfig(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    app_id: "test-app",
    region: "eu-west-1",
    link_origin: LINK_ORIGIN,
    ...overrides,
  };
}

export function testConfig(overrides: Record<string, unknown> = {}): AppConfig {
  return parseConfig(rawConfig(overrides));
}

export interface FakeLimiter extends RateLimiter {
  calls: string[];
}

export function fakeLimiter(allow = true): FakeLimiter {
  const calls: string[] = [];
  return {
    calls,
    limit({ key }) {
      calls.push(key);
      return Promise.resolve({ success: allow });
    },
  };
}

export type FakeLimiters = Record<LimiterName, FakeLimiter> & Limiters;

export function fakeLimiters(): FakeLimiters {
  return {
    authorize: fakeLimiter(),
    callback: fakeLimiter(),
    token: fakeLimiter(),
    static: fakeLimiter(),
    health: fakeLimiter(),
  };
}

export type Script = (request: UpstreamRequest, attempt: number) => UpstreamResult;

export interface FakeUpstream extends Upstream {
  requests: UpstreamRequest[];
}

export function htmlResult(status = 200, headers: Record<string, string> = {}): UpstreamResult {
  return {
    kind: "response",
    status,
    headers: new Headers({ "content-type": "text/html; charset=utf-8", "x-amzn-requestid": "must-not-pass", "x-vb-origin": "link", ...headers }),
    body: new TextEncoder().encode("<p>page</p>"),
  };
}

export function jsonResult(status: number, body: unknown, headers: Record<string, string> = {}): UpstreamResult {
  return {
    kind: "response",
    status,
    headers: new Headers({ "content-type": "application/json", "x-amzn-requestid": "must-not-pass", "x-vb-origin": "link", ...headers }),
    body: new TextEncoder().encode(JSON.stringify(body)),
  };
}

/** The answer as the platform in front of the function would make it: the origin marker is missing. */
export function unmarked(result: UpstreamResult): UpstreamResult {
  if (result.kind !== "response") {
    return result;
  }
  const headers = new Headers(result.headers);
  headers.delete("x-vb-origin");
  return { ...result, headers };
}

/** An answer made by the link function: it carries the origin marker. */
export const FUNCTION_MARKER = { "x-vb-origin": "link" } as const;

export function fakeUpstream(script: Script = () => htmlResult()): FakeUpstream {
  const requests: UpstreamRequest[] = [];
  return {
    requests,
    send(request) {
      requests.push(request);
      return Promise.resolve(script(request, requests.length - 1));
    },
  };
}

export interface Rig {
  handle: (request: Request) => Promise<Response>;
  limiters: FakeLimiters;
  upstream: FakeUpstream;
  config: AppConfig;
}

export function rig(options: { config?: Record<string, unknown>; script?: Script; address?: string | null } = {}): Rig {
  const config = testConfig(options.config);
  const limiters = fakeLimiters();
  const upstream = fakeUpstream(options.script);
  const address = options.address === undefined ? "203.0.113.7" : options.address;
  const deps: Deps = {
    limiters,
    keyHasher: testHasher,
    upstream,
    credentialFingerprint: testFingerprint,
    clientAddress: () => address,
  };
  return { handle: createHandler(config, deps), limiters, upstream, config };
}

export const FORM = "application/x-www-form-urlencoded";

/** The origin of the link host: what a browser sends as `Origin` when the address form posts to itself. */
export const OWN_ORIGIN = `https://${HOST}`;

/**
 * A form POST. The address form post (`/oauth/authorize`) carries the `Origin` of the page it comes
 * from, as a browser sends it, unless a test passes its own `origin` (or `sec-fetch-site`).
 */
export function post(path: string, body: BodyInit = "a=b", headers: Record<string, string> = {}): Request {
  const own: Record<string, string> =
    path.split("?")[0] === "/oauth/authorize" && !("origin" in headers) && !("sec-fetch-site" in headers) ? { origin: OWN_ORIGIN } : {};
  return new Request(`https://${HOST}${path}`, { method: "POST", body, headers: { "content-type": FORM, ...own, ...headers } });
}

export function get(path: string, headers: Record<string, string> = {}): Request {
  return new Request(`https://${HOST}${path}`, { method: "GET", headers });
}

/** Basic credentials made up for the tests: base64("client:secret"). */
export const BASIC = "Basic Y2xpZW50OnNlY3JldA==";
