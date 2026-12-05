import { env } from "cloudflare:workers";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createUpstream } from "../src/adapters/upstream.js";
import type { Env } from "../src/adapters/env.js";
import { ConfigError, parseConfig } from "../src/core/config.js";
import { createHandler } from "../src/core/handler.js";
import { LIMIT_POLICY } from "../src/core/limits.js";
import worker from "../src/index.js";
import { checkLogSettings } from "../check/log-settings.mjs";
import wrangler from "../wrangler.json";
import {
  BASIC,
  fakeLimiters,
  get,
  HOST,
  post,
  rawConfig,
  TEST_ACCESS_KEY_ID,
  TEST_HASH_SECRET,
  TEST_SECRET_ACCESS_KEY,
  testConfig,
  testFingerprint,
  testHasher,
} from "./helpers.js";

afterEach(() => {
  vi.restoreAllMocks();
});

const COMBINED = JSON.stringify({ access_key_id: TEST_ACCESS_KEY_ID, secret_access_key: TEST_SECRET_ACCESS_KEY });

function envWith(overrides: Record<string, unknown> = {}): Env {
  return {
    ...(env as unknown as Env),
    APP_CONFIG: rawConfig(),
    AWS_CREDENTIALS: COMBINED,
    RATE_LIMIT_KEY_SECRET: TEST_HASH_SECRET,
    ...overrides,
  };
}

/** A fresh bindings object per call: the entry point caches its handler per object. */
function request(path = "/healthz"): Request {
  return new Request(`https://${HOST}${path}`);
}

describe("worker entry fails closed on a broken deployment", () => {
  it("names a missing signing secret", async () => {
    await expect(worker.fetch(request(), envWith({ AWS_CREDENTIALS: undefined }))).rejects.toThrow(/AWS_CREDENTIALS is missing/);
  });

  it("refuses a leftover legacy secret", async () => {
    await expect(worker.fetch(request(), envWith({ AWS_ACCESS_KEY_ID: TEST_ACCESS_KEY_ID }))).rejects.toThrow(
      /legacy secret AWS_ACCESS_KEY_ID/,
    );
  });

  it("names a missing or short rate limit secret", async () => {
    await expect(worker.fetch(request(), envWith({ RATE_LIMIT_KEY_SECRET: undefined }))).rejects.toThrow(ConfigError);
    await expect(worker.fetch(request(), envWith({ RATE_LIMIT_KEY_SECRET: "short" }))).rejects.toThrow(/RATE_LIMIT_KEY_SECRET/);
  });

  it("names a missing limiter binding", async () => {
    await expect(worker.fetch(request(), envWith({ RL_TOKEN: undefined }))).rejects.toThrow(/RL_TOKEN/);
  });

  it("names a broken APP_CONFIG", async () => {
    await expect(worker.fetch(request(), envWith({ APP_CONFIG: rawConfig({ link_origin: "https://evil.example.org" }) }))).rejects.toThrow(
      /link_origin/,
    );
  });

  it("lists every problem at once and never repeats a secret", async () => {
    const error = await worker
      .fetch(request(), envWith({ AWS_CREDENTIALS: '{"access_key_id":"short"}', RATE_LIMIT_KEY_SECRET: "short", APP_CONFIG: undefined }))
      .catch((caught: unknown) => caught);
    expect(error).toBeInstanceOf(ConfigError);
    const message = (error as Error).message;
    expect(message).toMatch(/APP_CONFIG/);
    expect(message).toMatch(/AWS_CREDENTIALS/);
    expect(message).toMatch(/RATE_LIMIT_KEY_SECRET/);
    expect(message).not.toContain(TEST_SECRET_ACCESS_KEY);
  });

  it("serves once everything is set", async () => {
    expect((await worker.fetch(request("/nope"), envWith())).status).toBe(404);
  });
});

describe("worker entry with the real bindings", () => {
  it("signs for eu-west-1 and sends only the built headers to the function URL", async () => {
    const seen: Request[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      seen.push(input as Request);
      return Promise.resolve(new Response("<p>x</p>", { headers: { "content-type": "text/html", "x-vb-origin": "link" } }));
    });
    const incoming = new Request(`https://${HOST}/oauth/token?leak=1`, {
      method: "POST",
      body: "grant_type=refresh_token",
      headers: {
        "content-type": "application/x-www-form-urlencoded",
        authorization: BASIC,
        "cf-connecting-ip": "203.0.113.7",
        "user-agent": "x",
        "x-vb-client-authorization": "Basic c3Bvb2Y=",
      },
    });
    const response = await worker.fetch(incoming, envWith());
    expect(response.status).toBe(200);
    expect(seen).toHaveLength(1);
    const outgoing = seen[0];
    expect(outgoing?.url).toBe("https://exampleexampleexample.lambda-url.eu-west-1.on.aws/oauth/token");
    expect(outgoing?.redirect).toBe("manual");
    expect(outgoing?.headers.get("x-vb-client-authorization")).toBe(BASIC);
    const auth = outgoing?.headers.get("authorization") ?? "";
    expect(auth).toMatch(/^AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE0000000\/\d{8}\/eu-west-1\/lambda\/aws4_request/);
    expect(auth).toContain("x-vb-client-authorization");
    expect(auth).not.toContain("Basic");
    const names = [...(outgoing?.headers.keys() ?? [])].sort();
    expect(names).toEqual(
      ["authorization", "content-type", "x-amz-content-sha256", "x-amz-date", "x-vb-client-authorization"].sort(),
    );
    const haystack = [outgoing?.url, ...[...(outgoing?.headers ?? [])].flat()].join("\n");
    for (const value of ["203.0.113.7", "leak=1", "Basic c3Bvb2Y="]) {
      expect(haystack).not.toContain(value);
    }
  });

  it("limits POST /oauth/authorize per IP through the real rate limiting binding", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(() => Promise.resolve(new Response("<p>x</p>", { headers: { "x-vb-origin": "link" } })));
    const statuses: number[] = [];
    const bindings = envWith();
    const form = (address: string): Request =>
      new Request(`https://${HOST}/oauth/authorize`, {
        method: "POST",
        body: "a=b",
        headers: { "content-type": "application/x-www-form-urlencoded", origin: `https://${HOST}`, "cf-connecting-ip": address },
      });
    for (let i = 0; i < 25; i += 1) {
      statuses.push((await worker.fetch(form("198.51.100.77"), bindings)).status);
    }
    expect(statuses).toContain(429);
    expect((await worker.fetch(form("198.51.100.78"), bindings)).status).toBe(200);
  });
});

describe("signing a request to the function URL", () => {
  it("is deterministic: the same call at the same time gives the same Authorization header", async () => {
    const sent: Request[] = [];
    const upstream = createUpstream({
      credentials: { accessKeyId: TEST_ACCESS_KEY_ID, secretAccessKey: TEST_SECRET_ACCESS_KEY },
      fetchImpl: (input) => {
        sent.push(input);
        return Promise.resolve(new Response("ok", { headers: { "x-vb-origin": "link" } }));
      },
      now: () => new Date("2026-12-03T10:00:00Z"),
    });
    const handle = createHandler(testConfig(), {
      limiters: fakeLimiters(),
      keyHasher: testHasher,
      credentialFingerprint: testFingerprint,
      upstream,
      clientAddress: () => "203.0.113.7",
    });
    await handle(post("/oauth/token", "grant_type=refresh_token", { authorization: BASIC }));
    await handle(post("/oauth/token", "grant_type=refresh_token", { authorization: BASIC }));
    const [first, second] = sent;
    expect(first?.headers.get("authorization")).toBe(second?.headers.get("authorization"));
    expect(first?.headers.get("x-amz-date")).toBe("20261203T100000Z");
    expect(first?.headers.get("authorization")).toBe(PINNED_AUTHORIZATION);
  });

  it("does not follow redirects of the function", async () => {
    const sent: Request[] = [];
    const upstream = createUpstream({
      credentials: { accessKeyId: TEST_ACCESS_KEY_ID, secretAccessKey: TEST_SECRET_ACCESS_KEY },
      fetchImpl: (input) => {
        sent.push(input);
        return Promise.resolve(new Response(null, { status: 302, headers: { location: "https://x.example/", "x-vb-origin": "link" } }));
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
    const response = await handle(get("/oauth/callback?state=s&assertion=a"));
    expect(response.status).toBe(302);
    expect(response.headers.get("location")).toBe("https://x.example/");
    expect(sent[0]?.redirect).toBe("manual");
  });

  it("reports a timeout of its own deadline as a timeout, not as an answer", async () => {
    const upstream = createUpstream({
      credentials: { accessKeyId: TEST_ACCESS_KEY_ID, secretAccessKey: TEST_SECRET_ACCESS_KEY },
      fetchImpl: (input) =>
        new Promise<Response>((_resolve, reject) => {
          input.signal.addEventListener("abort", () => {
            reject(input.signal.reason as Error);
          });
        }),
      now: () => new Date("2026-12-03T10:00:00Z"),
    });
    const result = await upstream.send({
      region: "eu-west-1",
      origin: "https://exampleexampleexample.lambda-url.eu-west-1.on.aws",
      target: "/oauth/token",
      method: "POST",
      headers: new Headers(),
      body: new Uint8Array(0),
      timeoutMs: 20,
    });
    expect(result).toEqual({ kind: "timeout" });
  });
});

describe("privacy: nothing is logged", () => {
  it("writes nothing to the console on success, refusal or failure paths", async () => {
    const spies = (["log", "info", "warn", "error", "debug", "trace"] as const).map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("boom 203.0.113.7"));
    const bindings = envWith();
    await worker.fetch(request("/nope"), bindings);
    await worker.fetch(new Request(`http://${HOST}/oauth/authorize`), bindings);
    await worker.fetch(request("/oauth/authorize"), bindings);
    await worker.fetch(
      new Request(`https://${HOST}/oauth/token`, {
        method: "POST",
        body: "x",
        headers: { "content-type": "application/x-www-form-urlencoded", authorization: BASIC },
      }),
      bindings,
    );
    await worker.fetch(request(), envWith()).catch(() => undefined);
    await worker.fetch(request(), envWith({ AWS_CREDENTIALS: undefined })).catch(() => undefined);
    for (const spy of spies) {
      expect(spy).not.toHaveBeenCalled();
    }
  });
});

describe("the wrangler template keeps nothing", () => {
  const keys = Object.keys(wrangler);

  it("passes the same check the owner runs on the deployed copy", () => {
    expect(checkLogSettings(wrangler)).toEqual([]);
  });

  it("states observability and logpush off instead of relying on defaults", () => {
    expect(wrangler.observability).toEqual({ enabled: false });
    expect(wrangler.logpush).toBe(false);
    expect(keys).not.toContain("tail_consumers");
  });

  it("flags every way of switching a log back on", () => {
    const good = JSON.parse(JSON.stringify(wrangler)) as Record<string, unknown>;
    const bad: Record<string, unknown>[] = [
      { ...good, observability: { enabled: true } },
      { ...good, observability: { enabled: false, logs: { enabled: true } } },
      { ...good, observability: undefined },
      { ...good, logpush: true },
      { ...good, logpush: undefined },
      { ...good, tail_consumers: [{ service: "tail" }] },
      { ...good, workers_dev: true },
      { ...good, env: { production: { observability: { enabled: true } } } },
      { ...good, env: { production: { tail_consumers: [{ service: "tail" }] } } },
      { ...good, preview_urls: true },
      { ...good, streaming_tail_consumers: [{ service: "tail" }] },
      { ...good, env: { production: { workers_dev: true } } },
      { ...good, env: { production: { preview_urls: true } } },
      { ...good, env: { production: { streaming_tail_consumers: [{ service: "tail" }] } } },
    ];
    for (const config of bad) {
      expect(checkLogSettings(config), JSON.stringify(config).slice(0, 80)).not.toEqual([]);
    }
    expect(checkLogSettings(null)).not.toEqual([]);
  });

  it("accepts an environment that leaves the address settings out or keeps them off", () => {
    const good = JSON.parse(JSON.stringify(wrangler)) as Record<string, unknown>;
    const withEnv = { ...good, env: { production: { workers_dev: false, preview_urls: false }, staging: {} } };
    expect(checkLogSettings(withEnv)).toEqual([]);
  });

  it("declares no storage, queue, analytics or database binding", () => {
    const forbidden = [
      "kv_namespaces",
      "durable_objects",
      "d1_databases",
      "r2_buckets",
      "analytics_engine_datasets",
      "queues",
      "hyperdrive",
      "vectorize",
      "ai",
      "services",
      "pipelines",
      "workflows",
      "migrations",
      "triggers",
      "browser",
      "images",
    ];
    for (const key of forbidden) {
      expect(keys, key).not.toContain(key);
    }
  });

  it("uses only the keys this Worker needs", () => {
    const allowed = new Set([
      "$schema",
      "name",
      "main",
      "compatibility_date",
      "workers_dev",
      "preview_urls",
      "observability",
      "logpush",
      "vars",
      "ratelimits",
    ]);
    expect(keys.filter((key) => !allowed.has(key))).toEqual([]);
  });

  it("serves only the custom route, never a workers.dev address", () => {
    expect(wrangler.workers_dev).toBe(false);
    expect(wrangler.preview_urls).toBe(false);
  });

  it("holds a valid app configuration", () => {
    expect(parseConfig(wrangler.vars.APP_CONFIG).region).toBe("eu-west-1");
  });

  it("declares exactly the limiter bindings of LIMIT_POLICY, with its counts and windows", () => {
    const declared = wrangler.ratelimits.map((entry) => ({
      binding: entry.name,
      limit: entry.simple.limit,
      periodSeconds: entry.simple.period,
    }));
    const policy = Object.values(LIMIT_POLICY);
    expect(declared).toHaveLength(policy.length);
    expect(declared).toEqual(expect.arrayContaining(policy));
    expect(new Set(wrangler.ratelimits.map((entry) => entry.namespace_id)).size).toBe(policy.length);
  });

  it("holds no secret value, and the hash secret is never declared in the file", () => {
    const text = JSON.stringify(wrangler);
    expect(text).not.toMatch(/AKIA[A-Z0-9]{12,}/);
    expect(text).not.toMatch(/secret/i);
    expect(text).not.toContain("RATE_LIMIT_KEY_SECRET");
  });
});

const PINNED_AUTHORIZATION =
  "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE0000000/20261203/eu-west-1/lambda/aws4_request, SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date;x-vb-client-authorization, Signature=9f76182a4cd151e32d4ae10d527649022be5e9cf70b3010bc1fa6d408545e009"; // computed independently with node:crypto
