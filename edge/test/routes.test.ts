import { describe, expect, it } from "vitest";
import { matchRoute } from "../src/core/routes.js";
import { get, post, rig } from "./helpers.js";

function idOf(method: string, path: string): string {
  const match = matchRoute(method, path);
  return match.kind === "match" ? match.route.id : match.kind;
}

describe("route allow-list (ADR 0001 section 12)", () => {
  it("matches exactly the five paths with the methods of section 6", () => {
    expect(idOf("GET", "/oauth/authorize")).toBe("authorize_page");
    expect(idOf("POST", "/oauth/authorize")).toBe("authorize_submit");
    expect(idOf("GET", "/oauth/callback")).toBe("callback");
    expect(idOf("POST", "/oauth/token")).toBe("token");
    expect(idOf("GET", "/static/font.woff2")).toBe("static");
    expect(idOf("GET", "/static/fonts/a-1.woff2")).toBe("static");
    expect(idOf("GET", "/healthz")).toBe("health");
  });

  it.each([
    ["GET", "/"],
    ["GET", "/oauth"],
    ["GET", "/oauth/authorize/"],
    ["GET", "/oauth/token/"],
    ["GET", "/OAUTH/authorize"],
    ["GET", "/static"],
    ["GET", "/static/"],
    ["GET", "/static/.hidden"],
    ["GET", "/static/a%2Fb"],
    ["GET", "/static/a/b/c/d"],
    ["GET", "/static/a b"],
    ["GET", "/v1/push"],
    ["POST", "/healthz/"],
    ["GET", "/admin"],
  ])("answers %s %s with not_found", (method, path) => {
    expect(idOf(method, path)).toBe("not_found");
  });

  it("answers a wrong method with method_not_allowed and the allowed methods", () => {
    expect(matchRoute("POST", "/oauth/callback")).toEqual({ kind: "method_not_allowed", allow: "GET" });
    expect(matchRoute("GET", "/oauth/token")).toEqual({ kind: "method_not_allowed", allow: "POST" });
    expect(matchRoute("DELETE", "/oauth/authorize")).toEqual({ kind: "method_not_allowed", allow: "GET, POST" });
    expect(matchRoute("HEAD", "/healthz")).toEqual({ kind: "method_not_allowed", allow: "GET" });
    expect(matchRoute("POST", "/static/x.css")).toEqual({ kind: "method_not_allowed", allow: "GET" });
  });

  it("gives the token route a deadline below Amazon's 4.5 s", () => {
    const match = matchRoute("POST", "/oauth/token");
    expect(match.kind === "match" ? match.route.timeoutCapMs : null).toBeLessThan(4500);
  });
});

describe("routing through the handler", () => {
  it("never reaches the function for an unknown path or method, and answers without a body", async () => {
    const r = rig();
    const unknown = await r.handle(get("/nope"));
    expect(unknown.status).toBe(404);
    expect(await unknown.text()).toBe("");
    const wrong = await r.handle(get("/oauth/token"));
    expect(wrong.status).toBe(405);
    expect(wrong.headers.get("allow")).toBe("POST");
    expect(r.upstream.requests).toHaveLength(0);
    expect(r.limiters.token.calls).toEqual([]);
  });

  it("resolves dot segments before matching, so a path cannot slip past the list", async () => {
    const r = rig();
    // The URL parser turns this into /oauth/token, a POST-only route.
    expect((await r.handle(get("/static/../oauth/token"))).status).toBe(405);
    expect((await r.handle(get("/static/%2e%2e/%2e%2e/admin"))).status).toBe(404);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("refuses plain http", async () => {
    const r = rig();
    const response = await r.handle(new Request("http://voice.example.test/oauth/authorize"));
    expect(response.status).toBe(403);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("forwards the query string of the authorize page and the callback, rebuilt in the received order", async () => {
    const r = rig();
    await r.handle(get("/oauth/authorize?state=s%2B1&client_id=c&redirect_uri=https%3A%2F%2Fa.example%2Fb%3Fx%3D1&scope=a+b"));
    await r.handle(get("/oauth/callback?state=s&assertion=a.b-c_d"));
    expect(r.upstream.requests[0]?.target).toBe(
      "/oauth/authorize?state=s%2B1&client_id=c&redirect_uri=https%3A%2F%2Fa.example%2Fb%3Fx%3D1&scope=a%20b",
    );
    expect(r.upstream.requests[1]?.target).toBe("/oauth/callback?state=s&assertion=a.b-c_d");
  });

  it("drops the query string on every other route", async () => {
    const r = rig();
    await r.handle(get("/static/x.css?ip=203.0.113.7"));
    await r.handle(get("/healthz?x=1"));
    await r.handle(post("/oauth/token?client_secret=leak", "a=b"));
    await r.handle(post("/oauth/authorize?x=1", "a=b"));
    expect(r.upstream.requests.map((request) => request.target)).toEqual([
      "/static/x.css",
      "/healthz",
      "/oauth/token",
      "/oauth/authorize",
    ]);
  });

  it("refuses an over-long query string of the authorize page with 414", async () => {
    const r = rig();
    const response = await r.handle(get(`/oauth/callback?assertion=${"a".repeat(8200)}`));
    expect(response.status).toBe(414);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("sends GET without a body and POST with the received bytes", async () => {
    const r = rig();
    await r.handle(get("/oauth/authorize"));
    await r.handle(post("/oauth/authorize", "address=example.org"));
    expect(r.upstream.requests[0]?.body).toBeNull();
    expect(new TextDecoder().decode(r.upstream.requests[1]?.body ?? new Uint8Array())).toBe("address=example.org");
    expect(r.upstream.requests.every((request) => request.region === "eu-west-1")).toBe(true);
  });

  it("returns the function's redirect as it is, with its Location header", async () => {
    const r = rig({
      script: () => ({
        kind: "response",
        status: 303,
        headers: new Headers({ location: "https://server.example.org/connect", "set-cookie": "x=1", "x-vb-origin": "link" }),
        body: new Uint8Array(0),
      }),
    });
    const response = await r.handle(post("/oauth/authorize"));
    expect(response.status).toBe(303);
    expect(response.headers.get("location")).toBe("https://server.example.org/connect");
    expect(response.headers.has("set-cookie")).toBe(false);
  });
});
