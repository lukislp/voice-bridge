import { describe, expect, it } from "vitest";
import { buildUpstreamHeaders, sameOriginHeaders } from "../src/core/headers.js";
import { matchRoute } from "../src/core/routes.js";
import { get, OWN_ORIGIN, post, rig } from "./helpers.js";

const SUBMIT = "/oauth/authorize";

describe("sameOriginHeaders", () => {
  it("accepts an Origin equal to the site's own and forwards that exact value", () => {
    expect(sameOriginHeaders(new Headers({ origin: OWN_ORIGIN }), OWN_ORIGIN)).toEqual({ origin: OWN_ORIGIN });
  });

  it("forwards Sec-Fetch-Site only as the exact value same-origin", () => {
    expect(sameOriginHeaders(new Headers({ origin: OWN_ORIGIN, "sec-fetch-site": "same-origin" }), OWN_ORIGIN)).toEqual({
      origin: OWN_ORIGIN,
      secFetchSite: "same-origin",
    });
    expect(sameOriginHeaders(new Headers({ origin: OWN_ORIGIN, "sec-fetch-site": "cross-site" }), OWN_ORIGIN)).toEqual({
      origin: OWN_ORIGIN,
    });
  });

  it("without an Origin, only Sec-Fetch-Site: same-origin counts", () => {
    expect(sameOriginHeaders(new Headers({ "sec-fetch-site": "same-origin" }), OWN_ORIGIN)).toEqual({ secFetchSite: "same-origin" });
    for (const site of ["cross-site", "same-site", "none", "Same-Origin", ""]) {
      expect(sameOriginHeaders(new Headers({ "sec-fetch-site": site }), OWN_ORIGIN)).toBeNull();
    }
    expect(sameOriginHeaders(new Headers(), OWN_ORIGIN)).toBeNull();
  });

  it.each([
    "https://evil.example",
    "null",
    "http://voice.example.test",
    "https://voice.example.test:8443",
    "https://voice.example.test/",
    "https://sub.voice.example.test",
    "HTTPS://VOICE.EXAMPLE.TEST",
  ])("refuses the Origin %s, even next to Sec-Fetch-Site: same-origin", (origin) => {
    expect(sameOriginHeaders(new Headers({ origin, "sec-fetch-site": "same-origin" }), OWN_ORIGIN)).toBeNull();
  });
});

describe("the address form post", () => {
  it("is refused with 403, no body of the request read and nothing sent to the function, when cross-site", async () => {
    const r = rig();
    for (const headers of [
      { origin: "https://evil.example" },
      { origin: "null" },
      { "sec-fetch-site": "cross-site" },
      { "sec-fetch-site": "same-site" },
    ]) {
      const response = await r.handle(post(SUBMIT, "address=x", headers));
      expect(response.status).toBe(403);
      expect(response.headers.has("set-cookie")).toBe(false);
      expect(await response.text()).toBe("The request does not come from this site.");
    }
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("is refused when it carries neither Origin nor Sec-Fetch-Site", async () => {
    const r = rig();
    const request = new Request(`${OWN_ORIGIN}${SUBMIT}`, {
      method: "POST",
      body: "address=x",
      headers: { "content-type": "application/x-www-form-urlencoded" },
    });
    expect((await r.handle(request)).status).toBe(403);
    expect(r.upstream.requests).toHaveLength(0);
  });

  it("goes through with the Origin of the site and forwards only the validated values", async () => {
    const r = rig();
    const response = await r.handle(post(SUBMIT, "address=x", { origin: OWN_ORIGIN, "sec-fetch-site": "same-origin", "sec-fetch-mode": "navigate" }));
    expect(response.status).toBe(200);
    const headers = r.upstream.requests[0]?.headers;
    expect(headers?.get("origin")).toBe(OWN_ORIGIN);
    expect(headers?.get("sec-fetch-site")).toBe("same-origin");
    expect(headers?.has("sec-fetch-mode")).toBe(false);
  });

  it("goes through on Sec-Fetch-Site: same-origin alone and forwards no Origin", async () => {
    const r = rig();
    const response = await r.handle(post(SUBMIT, "address=x", { "sec-fetch-site": "same-origin" }));
    expect(response.status).toBe(200);
    const headers = r.upstream.requests[0]?.headers;
    expect(headers?.has("origin")).toBe(false);
    expect(headers?.get("sec-fetch-site")).toBe("same-origin");
  });

  it("is counted by the rate limiter before it is refused", async () => {
    const r = rig();
    await r.handle(post(SUBMIT, "address=x", { origin: "https://evil.example" }));
    expect(r.limiters.authorize.calls).toHaveLength(1);
  });
});

describe("no other route forwards Origin or Sec-Fetch-Site, or checks them", () => {
  it("passes a foreign Origin on every other route without forwarding it", async () => {
    const r = rig();
    const foreign = { origin: "https://evil.example", "sec-fetch-site": "cross-site" };
    expect((await r.handle(get(SUBMIT, foreign))).status).toBe(200);
    expect((await r.handle(get("/oauth/callback", foreign))).status).toBe(200);
    expect((await r.handle(post("/oauth/token", "a=b", foreign))).status).toBe(200);
    expect((await r.handle(get("/static/x.css", foreign))).status).toBe(200);
    expect(r.upstream.requests).toHaveLength(4);
    for (const sent of r.upstream.requests) {
      expect(sent.headers.has("origin")).toBe(false);
      expect(sent.headers.has("sec-fetch-site")).toBe(false);
    }
  });

  it("only the address form post is marked", () => {
    const flags = (method: string, path: string): boolean => {
      const match = matchRoute(method, path);
      if (match.kind !== "match") {
        throw new Error("no route");
      }
      return match.route.sameOriginOnly;
    };
    expect(flags("POST", SUBMIT)).toBe(true);
    expect(flags("GET", SUBMIT)).toBe(false);
    expect(flags("GET", "/oauth/callback")).toBe(false);
    expect(flags("POST", "/oauth/token")).toBe(false);
  });

  it("buildUpstreamHeaders refuses the form post as cross_site", () => {
    const match = matchRoute("POST", SUBMIT);
    if (match.kind !== "match") {
      throw new Error("no route");
    }
    const result = buildUpstreamHeaders(
      match.route,
      new Headers({ "content-type": "application/x-www-form-urlencoded", origin: "https://evil.example" }),
      OWN_ORIGIN,
    );
    expect(result).toEqual({ ok: false, reason: "cross_site" });
  });
});