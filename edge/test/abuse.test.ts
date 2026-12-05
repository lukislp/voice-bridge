import { describe, expect, it } from "vitest";
import { createHandler } from "../src/core/handler.js";
import { LIMIT_POLICY } from "../src/core/limits.js";
import type { LimiterName } from "../src/core/routes.js";
import { BASIC, get, htmlResult, jsonResult, post, rig, testFingerprint, testHasher, unmarked, FORM } from "./helpers.js";
import { createKeyHasher } from "../src/adapters/keyed-hash.js";

describe("per-IP limits per route (ADR 0001 section 7, Abuse)", () => {
  const ROUTES: [string, () => Request, LimiterName][] = [
    ["GET /oauth/authorize", () => get("/oauth/authorize?x=1"), "authorize"],
    ["POST /oauth/authorize", () => post("/oauth/authorize"), "authorize"],
    ["GET /oauth/callback", () => get("/oauth/callback?x=1"), "callback"],
    ["POST /oauth/token", () => post("/oauth/token"), "token"],
    ["GET /static/style.css", () => get("/static/style.css"), "static"],
    ["GET /healthz", () => get("/healthz"), "health"],
  ];

  it("states the approved numbers: authorize 10, token 60, healthz 30 a minute, callback 10, static 60", () => {
    expect(LIMIT_POLICY.authorize).toMatchObject({ limit: 10, periodSeconds: 60 });
    expect(LIMIT_POLICY.token).toMatchObject({ limit: 60, periodSeconds: 60 });
    expect(LIMIT_POLICY.health).toMatchObject({ limit: 30, periodSeconds: 60 });
    expect(LIMIT_POLICY.callback).toMatchObject({ limit: 10, periodSeconds: 60 });
    expect(LIMIT_POLICY.static).toMatchObject({ limit: 60, periodSeconds: 60 });
  });

  it.each(ROUTES)("counts %s against exactly the %s limiter, once", async (_name, make, limiter) => {
    const r = rig();
    await r.handle(make());
    for (const name of Object.keys(r.limiters) as LimiterName[]) {
      expect(r.limiters[name].calls, name).toHaveLength(name === limiter ? 1 : 0);
    }
  });

  it.each(ROUTES)("answers %s with 429 and the window as Retry-After when its bucket is empty", async (_name, make, limiter) => {
    const r = rig();
    r.limiters[limiter].limit = () => Promise.resolve({ success: false });
    const response = await r.handle(make());
    expect(response.status).toBe(429);
    expect(response.headers.get("retry-after")).toBe(String(LIMIT_POLICY[limiter].periodSeconds));
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("lets the authorize page and the authorize form share one key, so together they get 10 a minute", async () => {
    const r = rig();
    await r.handle(get("/oauth/authorize"));
    await r.handle(post("/oauth/authorize"));
    expect(r.limiters.authorize.calls).toHaveLength(2);
    expect(r.limiters.authorize.calls[0]).toBe(r.limiters.authorize.calls[1]);
  });

  it("answers an exhausted token bucket with 429, a Retry-After and a JSON error, and calls nothing", async () => {
    const r = rig();
    r.limiters.token.limit = () => Promise.resolve({ success: false });
    const response = await r.handle(post("/oauth/token", "a=b", { authorization: BASIC }));
    expect(response.status).toBe(429);
    expect(response.headers.get("retry-after")).toBe("60");
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("answers an exhausted authorize bucket with a plain 429 page", async () => {
    const r = rig();
    r.limiters.authorize.limit = () => Promise.resolve({ success: false });
    const response = await r.handle(post("/oauth/authorize"));
    expect(response.status).toBe(429);
    expect(response.headers.get("retry-after")).toBe("60");
    expect(response.headers.get("content-type")).toMatch(/^text\/plain/);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("hands the limiter a keyed hash of the route group and the address, never the address", async () => {
    const r = rig({ address: "198.51.100.9" });
    await r.handle(post("/oauth/authorize"));
    await r.handle(post("/oauth/token"));
    expect(r.limiters.authorize.calls).toEqual([await testHasher.hash("ip", ["authorize", "198.51.100.9"])]);
    expect(r.limiters.token.calls).toEqual([await testHasher.hash("ip", ["token", "198.51.100.9"])]);
    expect(r.limiters.authorize.calls.concat(r.limiters.token.calls).join()).not.toContain("198.51.100.9");
    expect(r.limiters.authorize.calls[0]).not.toBe(r.limiters.token.calls[0]);
  });

  it("uses one shared key when the platform gives no address, never an empty or raw one", async () => {
    const r = rig({ address: null });
    await r.handle(post("/oauth/token"));
    expect(r.limiters.token.calls).toEqual([await testHasher.hash("ip", ["token", "unknown"])]);
  });

  it("fails closed when the key hash cannot be made", async () => {
    const r = rig();
    const handle = createHandler(r.config, {
      limiters: r.limiters,
      keyHasher: { hash: () => Promise.reject(new Error("no key")) },
      credentialFingerprint: testFingerprint,
      upstream: r.upstream,
      clientAddress: () => "198.51.100.9",
    });
    const response = await handle(post("/oauth/token"));
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
    expect(r.limiters.token.calls).toEqual([]);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("fails closed when the limiter itself throws", async () => {
    const r = rig();
    r.limiters.authorize.limit = () => Promise.reject(new Error("limiter down"));
    const response = await r.handle(post("/oauth/authorize"));
    expect(response.status).toBe(503);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("keys differ per secret", async () => {
    const other = createKeyHasher("another-test-only-secret-0123456789ab");
    expect(await other.hash("ip", ["token", "203.0.113.7"])).not.toBe(await testHasher.hash("ip", ["token", "203.0.113.7"]));
  });
});

describe("body size", () => {
  it("refuses a declared length over the cap before the limiter or the function is touched", async () => {
    const r = rig();
    const response = await r.handle(post("/oauth/token", "a=b", { "content-length": "4097" }));
    expect(response.status).toBe(413);
    expect(await response.json()).toEqual({ error: "invalid_request" });
    expect(r.limiters.token.calls).toHaveLength(0);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("stops a streamed body at the cap without a declared length", async () => {
    const r = rig();
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new Uint8Array(3000).fill(97));
        controller.enqueue(new Uint8Array(3000).fill(97));
        controller.close();
      },
    });
    const request = new Request("https://voice.example.test/oauth/token", {
      method: "POST",
      body: stream,
      headers: { "content-type": FORM },
      // @ts-expect-error duplex is required for a streamed request body in the Workers runtime types
      duplex: "half",
    });
    const response = await r.handle(request);
    expect(response.status).toBe(413);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("accepts a body at exactly the cap and refuses one byte more", async () => {
    const r = rig();
    expect((await r.handle(post("/oauth/token", "a".repeat(4096)))).status).toBe(200);
    expect((await r.handle(post("/oauth/token", "a".repeat(4097)))).status).toBe(413);
    expect((await r.handle(post("/oauth/authorize", "a".repeat(8192)))).status).toBe(200);
    expect((await r.handle(post("/oauth/authorize", "a".repeat(8193)))).status).toBe(413);
  });
});

describe("timeouts and function failures", () => {
  it("gives the token route a deadline below Amazon's 4.5 s, whatever the configuration says", async () => {
    const r = rig({ config: { upstream_timeout_ms: 25_000 } });
    await r.handle(post("/oauth/token"));
    await r.handle(post("/oauth/authorize"));
    await r.handle(get("/oauth/callback"));
    expect(r.upstream.requests[0]?.timeoutMs).toBe(4300);
    expect(r.upstream.requests[1]?.timeoutMs).toBe(25_000);
    expect(r.upstream.requests[2]?.timeoutMs).toBe(25_000);
  });

  it("keeps a lower configured deadline on the token route", async () => {
    const r = rig({ config: { upstream_timeout_ms: 2000 } });
    await r.handle(post("/oauth/token"));
    expect(r.upstream.requests[0]?.timeoutMs).toBe(2000);
  });

  it("answers 503 with a typed JSON error when the token call times out, and does not retry", async () => {
    const r = rig({ script: () => ({ kind: "timeout" }) });
    const response = await r.handle(post("/oauth/token"));
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
    expect(r.upstream.requests).toHaveLength(1);
  });

  it("answers 503 for a network error on another route, as plain text", async () => {
    const r = rig({ script: () => ({ kind: "network_error" }) });
    const response = await r.handle(get("/oauth/authorize"));
    expect(response.status).toBe(503);
    expect(response.headers.get("content-type")).toMatch(/^text\/plain/);
    expect(r.upstream.requests).toHaveLength(1);
  });

  it.each([
    ["a refused signature", htmlResult(403, { "x-amzn-errortype": "InvalidSignatureException" })],
    ["a platform throttle", jsonResult(429, { Message: "x" }, { "x-amzn-errortype": "TooManyRequestsException" })],
    ["a crashed function", unmarked(jsonResult(502, { message: "Internal server error" }))],
    ["a gateway timeout", unmarked(htmlResult(504))],
  ])("hides %s behind the Worker's own 503", async (_name, result) => {
    const r = rig({ script: () => result });
    const response = await r.handle(post("/oauth/token"));
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
  });

  it.each([502, 503, 504])("passes the function's own %i page through with its body", async (status) => {
    const r = rig({ script: () => htmlResult(status, { "x-vb-origin": "link", "cache-control": "no-store" }) });
    const response = await r.handle(get("/oauth/authorize"));
    expect(response.status).toBe(status);
    expect(await response.text()).toBe("<p>page</p>");
    expect(response.headers.get("content-type")).toMatch(/^text\/html/);
    expect(response.headers.get("x-vb-origin")).toBeNull();
    expect(response.headers.get("x-amzn-requestid")).toBeNull();
  });

  it("passes the function's own 503 JSON error on the token route", async () => {
    const r = rig({ script: () => jsonResult(503, { error: "temporarily_unavailable" }, { "x-vb-origin": "link" }) });
    const response = await r.handle(post("/oauth/token"));
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
  });

  it("does not trust a wrong marker value or a platform error that carries the marker", async () => {
    for (const result of [
      htmlResult(502, { "x-vb-origin": "other" }),
      htmlResult(502, { "x-vb-origin": "link", "x-amzn-errortype": "InternalFailure" }),
    ]) {
      const r = rig({ script: () => result });
      const response = await r.handle(get("/oauth/authorize"));
      expect(response.status).toBe(503);
      expect(response.headers.get("content-type")).toMatch(/^text\/plain/);
    }
  });

  it("passes the function's typed token errors through unchanged", async () => {
    const r = rig({
      script: () =>
        jsonResult(400, { error: "invalid_grant" }, { "cache-control": "no-store", "www-authenticate": 'Basic realm="x"' }),
    });
    const response = await r.handle(post("/oauth/token"));
    expect(response.status).toBe(400);
    expect(await response.json()).toEqual({ error: "invalid_grant" });
    expect(response.headers.get("www-authenticate")).toBe('Basic realm="x"');
  });
});
