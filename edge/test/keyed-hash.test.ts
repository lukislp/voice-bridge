import { describe, expect, it } from "vitest";
import { createKeyHasher } from "../src/adapters/keyed-hash.js";
import { ipLimitKey } from "../src/core/limits.js";
import { testHasher } from "./helpers.js";

describe("rate limit keys", () => {
  it("are stable for one secret and one input", async () => {
    expect(await testHasher.hash("ip", ["token", "203.0.113.7"])).toBe(await testHasher.hash("ip", ["token", "203.0.113.7"]));
  });

  it("differ per input, per limiter and per secret", async () => {
    const other = createKeyHasher("another-test-only-secret-0123456789ab");
    const base = await ipLimitKey(testHasher, "token", "203.0.113.7");
    expect(await ipLimitKey(testHasher, "token", "203.0.113.8")).not.toBe(base);
    expect(await ipLimitKey(testHasher, "authorize", "203.0.113.7")).not.toBe(base);
    expect(await ipLimitKey(other, "token", "203.0.113.7")).not.toBe(base);
  });

  it("cannot be confused by moving a part boundary", async () => {
    expect(await testHasher.hash("ip", ["ab", "c"])).not.toBe(await testHasher.hash("ip", ["a", "bc"]));
  });

  it("are 128 bits of base64url and contain none of the input", async () => {
    const key = await ipLimitKey(testHasher, "token", "203.0.113.7");
    expect(key).toMatch(/^[A-Za-z0-9_-]{22}$/);
    expect(key).not.toContain("203");
  });

  it("pins one value, so a change of the construction is noticed", async () => {
    // HMAC-SHA-256 over "ip\0token\0203.0.113.7" keyed with the test secret, first 16 bytes, base64url.
    expect(await ipLimitKey(testHasher, "token", "203.0.113.7")).toBe(PINNED_KEY);
  });
});

const PINNED_KEY = "45Y8mOCqKsa_sFLg-ZDUug";
