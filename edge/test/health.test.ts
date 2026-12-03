import { describe, expect, it } from "vitest";
import { createCredentialFingerprint, fingerprintAccessKeyId } from "../src/adapters/fingerprint.js";
import { get, htmlResult, jsonResult, rig, TEST_ACCESS_KEY_ID } from "./helpers.js";

describe("/healthz", () => {
  it("reports the one region and the credential fingerprint, and probes the function's /healthz", async () => {
    const r = rig({ script: () => jsonResult(200, { status: "ok" }) });
    const response = await r.handle(get("/healthz"));
    expect(response.status).toBe(200);
    expect(response.headers.get("cache-control")).toBe("no-store");
    const body = await response.json<Record<string, unknown>>();
    expect(body).toEqual({
      status: "ok",
      credential: await fingerprintAccessKeyId(TEST_ACCESS_KEY_ID),
      regions: { "eu-west-1": "ok" },
    });
    expect(r.upstream.requests).toHaveLength(1);
    expect(r.upstream.requests[0]).toMatchObject({ target: "/healthz", method: "GET", region: "eu-west-1" });
  });

  it.each([
    ["a timeout", { kind: "timeout" as const }],
    ["a network error", { kind: "network_error" as const }],
    ["a function error", jsonResult(500, {})],
    ["a refused signature", htmlResult(403, { "x-amzn-errortype": "InvalidSignatureException" })],
    ["a platform answer that claims 200", htmlResult(200, { "x-amzn-errortype": "Something" })],
  ])("answers 503 and down after %s", async (_name, result) => {
    const r = rig({ script: () => result });
    const response = await r.handle(get("/healthz"));
    expect(response.status).toBe(503);
    const body = await response.json<{ status: string; regions: Record<string, string> }>();
    expect(body.status).toBe("down");
    expect(body.regions).toEqual({ "eu-west-1": "unavailable" });
  });

  it("carries no secret and no origin, only the fingerprint", async () => {
    const r = rig();
    const text = await (await r.handle(get("/healthz"))).text();
    expect(text).not.toContain("test-only-secret");
    expect(text).not.toContain(TEST_ACCESS_KEY_ID);
    expect(text).not.toContain("lambda-url");
    expect(JSON.parse(text)).toHaveProperty("credential");
  });

  it("is counted by its own limiter and answered 429 when that is exhausted", async () => {
    const r = rig();
    r.limiters.health.limit = () => Promise.resolve({ success: false });
    const response = await r.handle(get("/healthz"));
    expect(response.status).toBe(429);
    expect(r.upstream.requests).toHaveLength(0);
  });
});

describe("credential fingerprint", () => {
  it("is the first 8 characters of base64url (no padding) SHA-256 of the access key id", async () => {
    const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode("AKIDEXAMPLE0000000")));
    const expected = btoa(String.fromCharCode(...digest)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "").slice(0, 8);
    expect(await fingerprintAccessKeyId("AKIDEXAMPLE0000000")).toBe(expected);
    expect(expected).toMatch(/^[A-Za-z0-9_-]{8}$/);
  });

  it("is computed once and then reused", async () => {
    const fingerprint = createCredentialFingerprint("AKIDEXAMPLE0000000");
    expect(await fingerprint()).toBe(await fingerprint());
  });

  it("differs between two access keys", async () => {
    expect(await fingerprintAccessKeyId("AKIDEXAMPLE0000001")).not.toBe(await fingerprintAccessKeyId("AKIDEXAMPLE0000002"));
  });
});
