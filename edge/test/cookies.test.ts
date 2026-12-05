import { describe, expect, it } from "vitest";
import { createUpstream } from "../src/adapters/upstream.js";
import { bindingCookieHeader, isBindingSetCookie, passedSetCookies } from "../src/core/headers.js";
import { createHandler } from "../src/core/handler.js";
import type { UpstreamResult } from "../src/core/ports.js";
import {
  fakeLimiters,
  get,
  post,
  rig,
  testConfig,
  testFingerprint,
  testHasher,
  TEST_ACCESS_KEY_ID,
  TEST_SECRET_ACCESS_KEY,
} from "./helpers.js";

const BIND = "__Host-vb_bind";
const VALUE = "Abc123_-xyzAbc123_-xyzAbc123_-xyzAbc123_-xyz";
const SET = `${BIND}=${VALUE}; Max-Age=600; Path=/; Secure; HttpOnly; SameSite=Lax`;
const CLEAR = `${BIND}=; Max-Age=0; Path=/; Secure; HttpOnly; SameSite=Lax`;

function withCookies(status: number, cookies: string[]): UpstreamResult {
  const headers = new Headers({ "content-type": "text/html" });
  for (const cookie of cookies) {
    headers.append("set-cookie", cookie);
  }
  headers.set("x-vb-origin", "link");
  return { kind: "response", status, headers, body: new Uint8Array(0) };
}

describe("request cookie: only the binding cookie, only on the callback", () => {
  it("forwards just the __Host-vb_bind pair and drops every other cookie", async () => {
    const r = rig();
    await r.handle(get("/oauth/callback?state=s", { cookie: `a=1; ${BIND}=${VALUE}; session=secret; b=2` }));
    const sent = r.upstream.requests[0];
    expect(sent?.headers.get("cookie")).toBe(`${BIND}=${VALUE}`);
    expect(JSON.stringify([...(sent?.headers ?? [])])).not.toContain("session");
  });

  it("forwards no cookie when only foreign cookies arrive", async () => {
    const r = rig();
    await r.handle(get("/oauth/callback", { cookie: "a=1; session=secret" }));
    expect(r.upstream.requests[0]?.headers.has("cookie")).toBe(false);
  });

  it.each([
    ["a value over 64 characters", `${BIND}=${"a".repeat(65)}`],
    ["a value outside base64url", `${BIND}=ab+cd/ef==`],
    ["an empty value", `${BIND}=`],
    ["a repeated binding cookie", `${BIND}=${VALUE}; ${BIND}=${VALUE}`],
    ["a look-alike name", `x${BIND}=${VALUE}; vb_bind=${VALUE}; ${BIND}x=${VALUE}`],
    ["a value with a quote", `${BIND}="${VALUE}"`],
  ])("drops %s", async (_name, cookie) => {
    expect(bindingCookieHeader(cookie)).toBeNull();
    const r = rig();
    await r.handle(get("/oauth/callback", { cookie }));
    expect(r.upstream.requests[0]?.headers.has("cookie")).toBe(false);
  });

  it("accepts a value of exactly 64 characters", () => {
    expect(bindingCookieHeader(`${BIND}=${"a".repeat(64)}`)).toBe(`${BIND}=${"a".repeat(64)}`);
  });

  it("forwards no cookie on any other route", async () => {
    const r = rig();
    const cookie = `${BIND}=${VALUE}; other=1`;
    await r.handle(get("/oauth/authorize", { cookie }));
    await r.handle(post("/oauth/authorize", "a=b", { cookie }));
    await r.handle(post("/oauth/token", "a=b", { cookie }));
    await r.handle(get("/static/x.css", { cookie }));
    await r.handle(get("/healthz", { cookie }));
    expect(r.upstream.requests).toHaveLength(5);
    for (const sent of r.upstream.requests) {
      expect(sent.headers.has("cookie")).toBe(false);
    }
  });

  it("signs the forwarded Cookie header, so the function URL accepts it", async () => {
    const sent: Request[] = [];
    const upstream = createUpstream({
      credentials: { accessKeyId: TEST_ACCESS_KEY_ID, secretAccessKey: TEST_SECRET_ACCESS_KEY },
      fetchImpl: (input) => {
        sent.push(input);
        return Promise.resolve(new Response("ok"));
      },
      now: () => new Date("2026-12-03T10:00:00Z"),
    });
    const handle = createHandler(testConfig(), {
      limiters: fakeLimiters(),
      keyHasher: testHasher,
      credentialFingerprint: testFingerprint,
      upstream,
      clientAddress: () => null,
    });
    await handle(get("/oauth/callback?state=s", { cookie: `x=1; ${BIND}=${VALUE}` }));
    expect(sent[0]?.headers.get("cookie")).toBe(`${BIND}=${VALUE}`);
    expect(sent[0]?.headers.get("authorization")).toMatch(/SignedHeaders=[^,]*\bcookie\b/);
  });
});

describe("response cookie: only the binding cookie, only on the authorize form and the callback", () => {
  it("passes the binding Set-Cookie on POST /oauth/authorize and drops a foreign one next to it", async () => {
    const r = rig({ script: () => withCookies(303, [SET, "session=evil; Path=/; Secure"]) });
    const response = await r.handle(post("/oauth/authorize"));
    expect(response.headers.getSetCookie()).toEqual([SET]);
  });

  it("passes the clearing cookie of the callback", async () => {
    const r = rig({ script: () => withCookies(302, [CLEAR]) });
    const response = await r.handle(get("/oauth/callback?state=s"));
    expect(response.headers.getSetCookie()).toEqual([CLEAR]);
  });

  it("drops a foreign Set-Cookie of upstream on every route", async () => {
    for (const path of ["/oauth/authorize", "/oauth/callback", "/static/x.css", "/oauth/token"]) {
      const r = rig({ script: () => withCookies(200, ["session=evil; Path=/"]) });
      const request = path === "/oauth/token" ? post(path) : get(path);
      expect((await r.handle(request)).headers.getSetCookie()).toEqual([]);
    }
  });

  it("drops the binding cookie on routes where it has no business", async () => {
    for (const request of [get("/oauth/authorize"), post("/oauth/token"), get("/static/x.css")]) {
      const r = rig({ script: () => withCookies(200, [SET]) });
      expect((await r.handle(request)).headers.getSetCookie()).toEqual([]);
    }
  });

  it("keeps several cookies apart instead of merging them", () => {
    const headers = new Headers();
    headers.append("set-cookie", "a=1; Path=/");
    headers.append("set-cookie", SET);
    headers.append("set-cookie", "b=2");
    expect(passedSetCookies(headers)).toEqual([SET]);
  });
});

describe("binding Set-Cookie attributes", () => {
  it("accepts what the function sets, and the clearing form", () => {
    expect(isBindingSetCookie(SET)).toBe(true);
    expect(isBindingSetCookie(CLEAR)).toBe(true);
    expect(isBindingSetCookie(`${BIND}=${VALUE}; secure; httponly; samesite=lax; path=/`)).toBe(true);
  });

  it.each([
    ["a foreign name", `vb_bind=${VALUE}; Path=/; Secure; HttpOnly; SameSite=Lax`],
    ["a Domain", `${BIND}=${VALUE}; Domain=example.org; Path=/; Secure; HttpOnly; SameSite=Lax`],
    ["no Secure", `${BIND}=${VALUE}; Path=/; HttpOnly; SameSite=Lax`],
    ["no HttpOnly", `${BIND}=${VALUE}; Path=/; Secure; SameSite=Lax`],
    ["SameSite=None", `${BIND}=${VALUE}; Path=/; Secure; HttpOnly; SameSite=None`],
    ["SameSite=Strict", `${BIND}=${VALUE}; Path=/; Secure; HttpOnly; SameSite=Strict`],
    ["no SameSite", `${BIND}=${VALUE}; Path=/; Secure; HttpOnly`],
    ["another Path", `${BIND}=${VALUE}; Path=/oauth; Secure; HttpOnly; SameSite=Lax`],
    ["no Path", `${BIND}=${VALUE}; Secure; HttpOnly; SameSite=Lax`],
    ["an unknown attribute", `${BIND}=${VALUE}; Path=/; Secure; HttpOnly; SameSite=Lax; Partitioned`],
    ["a repeated attribute", `${BIND}=${VALUE}; Path=/; Path=/; Secure; HttpOnly; SameSite=Lax`],
    ["a value outside base64url", `${BIND}=a b; Path=/; Secure; HttpOnly; SameSite=Lax`],
    ["a value over 64 characters", `${BIND}=${"a".repeat(65)}; Path=/; Secure; HttpOnly; SameSite=Lax`],
    ["a bad Max-Age", `${BIND}=${VALUE}; Max-Age=-1; Path=/; Secure; HttpOnly; SameSite=Lax`],
  ])("refuses %s", (_name, value) => {
    expect(isBindingSetCookie(value)).toBe(false);
  });
});
