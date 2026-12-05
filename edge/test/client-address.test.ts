import { describe, expect, it } from "vitest";
import { ipCountingUnit } from "../src/core/client-address.js";
import { ipLimitKey } from "../src/core/limits.js";
import { post, rig, testHasher } from "./helpers.js";

describe("the unit one limiter bucket counts for", () => {
  it("keeps an IPv4 address as it is", () => {
    expect(ipCountingUnit("203.0.113.7")).toBe("203.0.113.7");
    expect(ipCountingUnit("198.51.100.9")).toBe("198.51.100.9");
  });

  it("counts every address of one /64 as one client, in every textual form", () => {
    const unit = ipCountingUnit("2001:db8:1234:5678:1:2:3:4");
    expect(unit).toBe("2001:db8:1234:5678::/64");
    for (const same of [
      "2001:db8:1234:5678:ffff:ffff:ffff:ffff",
      "2001:0db8:1234:5678:0000:0000:0000:0001",
      "2001:DB8:1234:5678::1",
      "2001:db8:1234:5678::",
      "2001:db8:1234:5678:0:0:0:1%eth0",
    ]) {
      expect(ipCountingUnit(same), same).toBe(unit);
    }
  });

  it("tells two different /64 prefixes apart", () => {
    expect(ipCountingUnit("2001:db8:1234:5678::1")).not.toBe(ipCountingUnit("2001:db8:1234:5679::1"));
    expect(ipCountingUnit("2001:db8:1234:5678::1")).not.toBe(ipCountingUnit("2001:db8:1235:5678::1"));
  });

  it("reads a compressed prefix with the same value as its full form", () => {
    expect(ipCountingUnit("2001:db8::1")).toBe(ipCountingUnit("2001:0db8:0000:0000:0000:0000:0000:0001"));
    expect(ipCountingUnit("::1")).toBe("0:0:0:0::/64");
    expect(ipCountingUnit("::")).toBe("0:0:0:0::/64");
  });

  it("counts an IPv4-mapped IPv6 address as the IPv4 address it carries", () => {
    expect(ipCountingUnit("::ffff:203.0.113.7")).toBe("203.0.113.7");
    expect(ipCountingUnit("::FFFF:cb00:7107")).toBe("203.0.113.7");
    expect(ipCountingUnit("0:0:0:0:0:ffff:203.0.113.7")).toBe("203.0.113.7");
  });

  it("keeps a value that is no address as it is, to be hashed like any other", () => {
    for (const odd of ["unknown", "", "1.2.3", "300.1.1.1", "2001:db8::1::2", "2001:db8:1:2:3:4:5:6:7", "g::1", "1:2:3:4:5:6:7:1.2.3.4"]) {
      expect(ipCountingUnit(odd), odd).toBe(odd);
    }
  });
});

describe("the limiter key", () => {
  it("is shared by the addresses of one /64 and per limiter name", async () => {
    const a = await ipLimitKey(testHasher, "authorize", "2001:db8:1234:5678::1");
    const b = await ipLimitKey(testHasher, "authorize", "2001:db8:1234:5678:dead:beef:0:2");
    expect(a).toBe(b);
    expect(await ipLimitKey(testHasher, "token", "2001:db8:1234:5678::1")).not.toBe(a);
    expect(await ipLimitKey(testHasher, "authorize", "2001:db8:1234:5679::1")).not.toBe(a);
  });

  it("is unchanged for IPv4 and for a missing address (the pre-change key values)", async () => {
    expect(await ipLimitKey(testHasher, "authorize", "203.0.113.7")).toBe(await testHasher.hash("ip", ["authorize", "203.0.113.7"]));
    expect(await ipLimitKey(testHasher, "authorize", null)).toBe(await testHasher.hash("ip", ["authorize", "unknown"]));
  });
});

describe("one IPv6 /64 against the Worker", () => {
  it("gives every address of a /64 the same bucket and never hands out the address", async () => {
    const calls: string[] = [];
    for (const address of ["2001:db8:aaaa:bbbb::1", "2001:db8:aaaa:bbbb::2", "2001:db8:aaaa:bbbb:1:2:3:4"]) {
      const r = rig({ address });
      await r.handle(post("/oauth/authorize"));
      calls.push(...r.limiters.authorize.calls);
    }
    expect(calls).toHaveLength(3);
    expect(new Set(calls).size).toBe(1);
    expect(calls.join()).not.toContain("2001");
  });

  it("keeps two IPv4 clients apart and counts an IPv4 client by its own address", async () => {
    const first = rig({ address: "203.0.113.7" });
    const second = rig({ address: "203.0.113.8" });
    await first.handle(post("/oauth/authorize"));
    await second.handle(post("/oauth/authorize"));
    expect(first.limiters.authorize.calls[0]).toBe(await testHasher.hash("ip", ["authorize", "203.0.113.7"]));
    expect(first.limiters.authorize.calls[0]).not.toBe(second.limiters.authorize.calls[0]);
  });
});
