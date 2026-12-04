import { describe, expect, it } from "vitest";
import {
  buildUpstreamHeaders,
  CLIENT_AUTHORIZATION_HEADER,
  clientAuthorizationValue,
  normalizeFormContentType,
  pickResponseHeaders,
} from "../src/core/headers.js";
import { matchRoute } from "../src/core/routes.js";
import { BASIC, get, htmlResult, OWN_ORIGIN, post, rig } from "./helpers.js";

const IDENTIFYING = {
  "cf-connecting-ip": "203.0.113.7",
  "cf-ipcountry": "qq-country",
  "cf-ray": "abc123-FRA",
  "x-forwarded-for": "203.0.113.7",
  "x-real-ip": "203.0.113.7",
  "true-client-ip": "203.0.113.7",
  forwarded: "for=203.0.113.7",
  "user-agent": "Some Client/1.0",
  cookie: "session=secret",
  referer: "https://elsewhere.example/",
  origin: "https://elsewhere.example",
  "accept-language": "qq-QQ",
  "x-custom-tracking": "abc",
  via: "1.1 proxy",
};

function tokenRoute() {
  const match = matchRoute("POST", "/oauth/token");
  if (match.kind !== "match") {
    throw new Error("token route missing");
  }
  return match.route;
}

describe("content type", () => {
  it.each([
    ["application/x-www-form-urlencoded", true],
    ["Application/X-WWW-Form-Urlencoded; charset=UTF-8", true],
    ["application/x-www-form-urlencoded;charset=utf-8", true],
    ["application/x-www-form-urlencoded; charset=latin1", false],
    ["application/json", false],
    ["multipart/form-data; boundary=x", false],
    ["text/plain", false],
    [null, false],
  ])("%s -> %s", (value, accepted) => {
    expect(normalizeFormContentType(value)).toBe(accepted ? "application/x-www-form-urlencoded" : null);
  });
});

describe("client authorization", () => {
  it("accepts HTTP Basic credentials only", () => {
    expect(clientAuthorizationValue(BASIC)).toBe(BASIC);
    expect(clientAuthorizationValue("basic Y2xpZW50OnNlY3JldA==")).toBe("basic Y2xpZW50OnNlY3JldA==");
    expect(clientAuthorizationValue("Bearer abc")).toBeNull();
    expect(clientAuthorizationValue("AWS4-HMAC-SHA256 Credential=x")).toBeNull();
    expect(clientAuthorizationValue("Basic ")).toBeNull();
    expect(clientAuthorizationValue("Basic a b")).toBeNull();
    expect(clientAuthorizationValue(null)).toBeNull();
    expect(clientAuthorizationValue(`Basic ${"A".repeat(3000)}`)).toBeNull();
  });
});

describe("headers built for the function", () => {
  it("moves Authorization into the dedicated header on the token route", () => {
    const result = buildUpstreamHeaders(tokenRoute(), new Headers({ authorization: BASIC, "content-type": "application/x-www-form-urlencoded" }), OWN_ORIGIN);
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.headers.get(CLIENT_AUTHORIZATION_HEADER)).toBe(BASIC);
      expect(result.headers.has("authorization")).toBe(false);
    }
  });

  it("never copies a client-supplied X-VB header, whatever its name or case", () => {
    const incoming = new Headers({
      "content-type": "application/x-www-form-urlencoded",
      "X-VB-Client-Authorization": "Basic c3Bvb2Y6c3Bvb2Y=",
      "x-vb-anything": "spoof",
    });
    const result = buildUpstreamHeaders(tokenRoute(), incoming, OWN_ORIGIN);
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.headers.has(CLIENT_AUTHORIZATION_HEADER)).toBe(false);
      expect([...result.headers.keys()].filter((name) => name.startsWith("x-vb"))).toEqual([]);
    }
  });

  it("an Authorization that is not Basic is dropped, not moved", () => {
    const result = buildUpstreamHeaders(tokenRoute(), new Headers({ authorization: "Bearer t", "content-type": "application/x-www-form-urlencoded" }), OWN_ORIGIN);
    expect(result.ok && result.headers.has(CLIENT_AUTHORIZATION_HEADER)).toBe(false);
  });

  it("refuses a form route without a form content type", () => {
    expect(buildUpstreamHeaders(tokenRoute(), new Headers({ "content-type": "application/json" }), OWN_ORIGIN)).toEqual({
      ok: false,
      reason: "unsupported_media_type",
    });
  });
});

describe("what reaches the function, end to end through the handler", () => {
  it("carries only content-type and the moved credentials, never an identifying header", async () => {
    const r = rig();
    const request = post("/oauth/token", "grant_type=refresh_token", { authorization: BASIC });
    for (const [name, value] of Object.entries(IDENTIFYING)) {
      request.headers.set(name, value);
    }
    await r.handle(request);
    const sent = r.upstream.requests[0];
    expect([...(sent?.headers.keys() ?? [])].sort()).toEqual(["content-type", CLIENT_AUTHORIZATION_HEADER]);
    const haystack = [sent?.target, ...[...(sent?.headers ?? [])].flat()].join("\n");
    for (const value of Object.values(IDENTIFYING)) {
      expect(haystack).not.toContain(value);
    }
  });

  it("does not forward Authorization on any other route", async () => {
    const r = rig();
    await r.handle(post("/oauth/authorize", "a=b", { authorization: BASIC }));
    await r.handle(get("/oauth/callback", { authorization: BASIC }));
    await r.handle(get("/static/x.css", { authorization: BASIC }));
    await r.handle(get("/healthz", { authorization: BASIC }));
    for (const sent of r.upstream.requests) {
      expect(sent.headers.has("authorization")).toBe(false);
      expect(sent.headers.has(CLIENT_AUTHORIZATION_HEADER)).toBe(false);
    }
  });

  it("forwards no header at all for a GET page without a supported language", async () => {
    const r = rig();
    await r.handle(get("/oauth/authorize?a=b", { "user-agent": "x", "accept-language": "qq-QQ" }));
    await r.handle(get("/oauth/authorize?a=b", { "user-agent": "x" }));
    expect([...(r.upstream.requests[0]?.headers.keys() ?? [])]).toEqual([]);
    expect([...(r.upstream.requests[1]?.headers.keys() ?? [])]).toEqual([]);
  });

  it("forwards only the normalised language tag for a GET page, never the raw header", async () => {
    const r = rig();
    await r.handle(get("/oauth/authorize?a=b", { "user-agent": "x", "accept-language": "de-AT,de;q=0.9,en;q=0.8,fr;q=0.1" }));
    const headers = r.upstream.requests[0]?.headers;
    expect([...(headers?.keys() ?? [])]).toEqual(["accept-language"]);
    expect(headers?.get("accept-language")).toBe("de");
  });

  it("answers 415 before reading the body when the type is not a form", async () => {
    const r = rig();
    const response = await r.handle(post("/oauth/token", "{}", { "content-type": "application/json" }));
    expect(response.status).toBe(415);
    expect(await response.json()).toEqual({ error: "invalid_request" });
    expect(r.upstream.requests).toHaveLength(0);
  });
});

describe("response headers", () => {
  it("passes the allow-listed headers and drops the rest", () => {
    const picked = pickResponseHeaders(
      new Headers({
        "content-type": "text/html",
        "cache-control": "no-store",
        "content-security-policy": "default-src 'self'",
        "referrer-policy": "no-referrer",
        location: "https://x.example/",
        "www-authenticate": 'Basic realm="x"',
        "x-amzn-requestid": "1",
        "x-amzn-trace-id": "2",
        server: "x",
        "set-cookie": "a=b",
        date: "now",
      }),
    );
    expect([...picked.keys()].sort()).toEqual([
      "cache-control",
      "content-security-policy",
      "content-type",
      "location",
      "referrer-policy",
      "www-authenticate",
    ]);
  });

  it("adds no-store when the function says nothing, except for static assets", async () => {
    const r = rig({ script: () => htmlResult(200, {}) });
    expect((await r.handle(get("/oauth/authorize"))).headers.get("cache-control")).toBe("no-store");
    expect((await r.handle(get("/static/x.css"))).headers.get("cache-control")).toBeNull();
    const own = rig({ script: () => htmlResult(200, { "cache-control": "public, max-age=3600" }) });
    expect((await own.handle(get("/static/x.css"))).headers.get("cache-control")).toBe("public, max-age=3600");
  });
});
