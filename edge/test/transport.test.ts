import { describe, expect, it } from "vitest";
import { STRICT_TRANSPORT_SECURITY } from "../src/core/headers.js";
import { get, htmlResult, jsonResult, post, rig, unmarked } from "./helpers.js";

const HSTS = "strict-transport-security";

describe("origin marker: every function answer carries it", () => {
  it.each([200, 204, 302, 303, 400, 401, 403, 404, 429, 500, 502, 503, 504])(
    "answers 503 itself for an unmarked %i, so a platform answer never reaches a browser",
    async (status) => {
      const r = rig({ script: () => unmarked(htmlResult(status)) });
      const response = await r.handle(get("/oauth/authorize"));
      expect(response.status).toBe(503);
      expect(response.headers.get("content-type")).toMatch(/^text\/plain/);
      expect(await response.text()).toBe("The service is temporarily unavailable. Try again shortly.");
    },
  );

  it("answers the token route with a typed JSON error for an unmarked answer", async () => {
    const r = rig({ script: () => unmarked(jsonResult(200, { access_token: "from-a-stand-in" })) });
    const response = await r.handle(post("/oauth/token"));
    expect(response.status).toBe(503);
    expect(await response.json()).toEqual({ error: "temporarily_unavailable" });
  });

  it("passes a marked answer of any status and never forwards the marker", async () => {
    for (const status of [200, 400, 404, 429]) {
      const r = rig({ script: () => htmlResult(status) });
      const response = await r.handle(get("/oauth/authorize"));
      expect(response.status).toBe(status);
      expect(response.headers.get("x-vb-origin")).toBeNull();
    }
  });

  it("reports the function down on /healthz when its 200 is unmarked", async () => {
    const r = rig({ script: () => unmarked(jsonResult(200, { status: "ok" })) });
    const response = await r.handle(get("/healthz"));
    expect(response.status).toBe(503);
  });

  it("reports the function up on /healthz when its 200 is marked", async () => {
    const r = rig({ script: () => jsonResult(200, { status: "ok" }) });
    expect((await r.handle(get("/healthz"))).status).toBe(200);
  });
});

describe("HSTS", () => {
  it("is a one year max-age without preload or includeSubDomains", () => {
    expect(STRICT_TRANSPORT_SECURITY).toBe("max-age=31536000");
  });

  it("is on a page of the function, with the function's own headers kept", async () => {
    const r = rig({ script: () => htmlResult(200, { "content-security-policy": "default-src 'none'" }) });
    const response = await r.handle(get("/oauth/authorize"));
    expect(response.headers.get(HSTS)).toBe(STRICT_TRANSPORT_SECURITY);
    expect(response.headers.get("content-security-policy")).toBe("default-src 'none'");
  });

  it("is not taken from the function: the Worker's value wins", async () => {
    const r = rig({ script: () => htmlResult(200, { [HSTS]: "max-age=0" }) });
    expect((await r.handle(get("/oauth/authorize"))).headers.get(HSTS)).toBe(STRICT_TRANSPORT_SECURITY);
  });

  it("is on the health answer, up or down", async () => {
    expect((await rig().handle(get("/healthz"))).headers.get(HSTS)).toBe(STRICT_TRANSPORT_SECURITY);
    const down = await rig({ script: () => ({ kind: "network_error" }) }).handle(get("/healthz"));
    expect(down.status).toBe(503);
    expect(down.headers.get(HSTS)).toBe(STRICT_TRANSPORT_SECURITY);
  });

  it("is on every refusal of the Worker itself", async () => {
    const r = rig();
    const refusals = [
      await r.handle(new Request("http://voice.example.test/oauth/authorize")),
      await r.handle(get("/nowhere")),
      await r.handle(post("/healthz")),
      await r.handle(get("/oauth/authorize?" + "a".repeat(9000))),
      await r.handle(post("/oauth/token", "x".repeat(5000))),
      await r.handle(post("/oauth/token", "a=b", { "content-type": "text/plain" })),
      await r.handle(post("/oauth/authorize", "a=b", { origin: "https://elsewhere.example" })),
      await rig({ script: () => ({ kind: "timeout" }) }).handle(get("/oauth/authorize")),
    ];
    expect(refusals.map((response) => response.status)).toEqual([403, 404, 405, 414, 413, 415, 403, 503]);
    for (const response of refusals) {
      expect(response.headers.get(HSTS), String(response.status)).toBe(STRICT_TRANSPORT_SECURITY);
    }
  });

  it("is on a rate limit answer", async () => {
    const r = rig();
    r.limiters.authorize.limit = () => Promise.resolve({ success: false });
    const response = await r.handle(get("/oauth/authorize"));
    expect(response.status).toBe(429);
    expect(response.headers.get(HSTS)).toBe(STRICT_TRANSPORT_SECURITY);
  });
});
