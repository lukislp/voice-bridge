import { describe, expect, it } from "vitest";
import { ConfigError, parseConfig } from "../src/core/config.js";
import { selectCredentials } from "../src/core/credentials.js";
import { LINK_ORIGIN, rawConfig } from "./helpers.js";

const GOOD_COMBINED = JSON.stringify({ access_key_id: "AKIDEXAMPLE0000000", secret_access_key: "test-only-secret-not-a-real-key" });

describe("APP_CONFIG", () => {
  it("accepts the documented shape, as an object or as JSON text", () => {
    const fromObject = parseConfig(rawConfig());
    expect(fromObject.linkOrigin).toBe(LINK_ORIGIN);
    expect(fromObject.region).toBe("eu-west-1");
    expect(fromObject.upstreamTimeoutMs).toBe(10_000);
    expect(parseConfig(JSON.stringify(rawConfig()))).toEqual(fromObject);
  });

  it.each([
    ["missing", undefined],
    ["a number", 5],
    ["an array", []],
    ["invalid JSON text", "{nope"],
  ])("refuses a configuration that is %s", (_name, value) => {
    expect(() => parseConfig(value)).toThrow(ConfigError);
  });

  it.each([
    ["another region", { region: "eu-central-1" }, /region/],
    ["no region", { region: undefined }, /region/],
    ["a bad app id", { app_id: "Bad_ID" }, /app_id/],
    ["a plain http origin", { link_origin: "http://exampleexampleexample.lambda-url.eu-west-1.on.aws" }, /link_origin/],
    ["an origin with a path", { link_origin: `${LINK_ORIGIN}/x` }, /link_origin/],
    ["an origin with a port", { link_origin: `${LINK_ORIGIN}:8443` }, /link_origin/],
    ["an origin with credentials", { link_origin: "https://a:b@exampleexampleexample.lambda-url.eu-west-1.on.aws" }, /link_origin/],
    ["a foreign host", { link_origin: "https://evil.example.org" }, /Lambda function URL/],
    ["a function URL of another region", { link_origin: "https://exampleexampleexample.lambda-url.eu-central-1.on.aws" }, /Lambda function URL/],
    ["a look-alike suffix", { link_origin: "https://exampleexampleexample.lambda-url.eu-west-1.on.aws.evil.example" }, /Lambda function URL/],
    ["a period of 30", { limit_periods: { authorize: 30, token: 60, health: 60 } }, /limit_periods\.authorize/],
    ["a missing limiter period", { limit_periods: { authorize: 60, token: 60 } }, /limit_periods\.health/],
    ["a timeout of 500", { upstream_timeout_ms: 500 }, /upstream_timeout_ms/],
  ])("refuses %s", (_name, overrides, message) => {
    expect(() => parseConfig(rawConfig(overrides))).toThrow(message);
  });
});

describe("signing credential", () => {
  it("accepts the combined secret", () => {
    const selection = selectCredentials({ combined: GOOD_COMBINED, legacyPresent: [] });
    expect(selection).toEqual({
      ok: true,
      credentials: { accessKeyId: "AKIDEXAMPLE0000000", secretAccessKey: "test-only-secret-not-a-real-key" },
    });
  });

  it("refuses a missing secret", () => {
    expect(selectCredentials({ combined: undefined, legacyPresent: [] })).toEqual({
      ok: false,
      problems: ["secret AWS_CREDENTIALS is missing"],
    });
  });

  it("refuses every leftover legacy secret, even next to a good combined one", () => {
    const selection = selectCredentials({ combined: GOOD_COMBINED, legacyPresent: ["AWS_ACCESS_KEY_ID", "AWS_SESSION_TOKEN"] });
    expect(selection.ok).toBe(false);
    if (!selection.ok) {
      expect(selection.problems).toEqual([
        "legacy secret AWS_ACCESS_KEY_ID must not be set; use AWS_CREDENTIALS only",
        "legacy secret AWS_SESSION_TOKEN must not be set; use AWS_CREDENTIALS only",
      ]);
    }
  });

  it.each([
    ["not a string", 5],
    ["not JSON", "AKID:secret"],
    ["an array", "[]"],
    ["an unexpected member", JSON.stringify({ access_key_id: "AKIDEXAMPLE0000000", secret_access_key: "test-only-secret-not-a-real-key", extra: 1 })],
    ["a repeated member", '{"access_key_id":"AKIDEXAMPLE0000000","access_key_id":"AKIDEXAMPLE0000001","secret_access_key":"test-only-secret-not-a-real-key"}'],
    ["a bad access key id", JSON.stringify({ access_key_id: "short", secret_access_key: "test-only-secret-not-a-real-key" })],
    ["a short secret", JSON.stringify({ access_key_id: "AKIDEXAMPLE0000000", secret_access_key: "short" })],
  ])("refuses a combined secret that is %s, with a fixed text that never echoes the value", (_name, combined) => {
    const selection = selectCredentials({ combined, legacyPresent: [] });
    expect(selection.ok).toBe(false);
    if (!selection.ok) {
      const text = selection.problems.join(" ");
      expect(text).toMatch(/^secret AWS_CREDENTIALS is malformed \(/);
      expect(text).not.toContain("test-only-secret-not-a-real-key");
      expect(text).not.toContain("AKIDEXAMPLE0000000");
    }
  });
});
