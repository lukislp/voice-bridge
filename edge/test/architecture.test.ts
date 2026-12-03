import { describe, expect, it } from "vitest";
import wrangler from "../wrangler.json";

const core = import.meta.glob("../src/core/*.ts", { query: "?raw", import: "default", eager: true });
const adapters = import.meta.glob("../src/adapters/*.ts", { query: "?raw", import: "default", eager: true });
const entry = import.meta.glob("../src/index.ts", { query: "?raw", import: "default", eager: true });

const coreFiles = Object.entries(core);
const allSource = [...coreFiles, ...Object.entries(adapters), ...Object.entries(entry)];

function importsOf(source: string): string[] {
  return [...source.matchAll(/(?:from|import)\s*\(?\s*["']([^"']+)["']/g)].map((match) => match[1] ?? "");
}

describe("architecture: the core is pure", () => {
  it("finds the core modules (the other tests in this file would pass on an empty glob)", () => {
    expect(coreFiles.length).toBeGreaterThanOrEqual(10);
    expect(Object.keys(adapters).length).toBeGreaterThanOrEqual(5);
  });

  it("imports only sibling core modules", () => {
    for (const [file, source] of coreFiles) {
      for (const specifier of importsOf(source)) {
        expect(specifier, `${file} imports ${specifier}`).toMatch(/^\.\/[a-z0-9-]+\.js$/);
      }
    }
  });

  it("uses no Cloudflare runtime module and no AWS code", () => {
    for (const [file, source] of coreFiles) {
      expect(source, file).not.toMatch(/cloudflare:|@cloudflare|aws-sdk|@aws-sdk|aws4fetch/i);
    }
  });

  it("does not depend on the adapters", () => {
    for (const [file, source] of coreFiles) {
      expect(source, file).not.toMatch(/adapters/);
    }
  });

  it("makes no network call and reads no clock or randomness itself", () => {
    for (const [file, source] of coreFiles) {
      expect(source, file).not.toMatch(/\bfetch\s*\(|Date\.now|new Date\(|Math\.random|crypto\./);
    }
  });

  it("keeps signing in the adapter layer", () => {
    const signer = Object.keys(adapters).find((file) => file.endsWith("/sigv4.ts"));
    expect(signer).toBeDefined();
    expect(coreFiles.some(([, source]) => /signRequest|AWS4-HMAC/.test(source))).toBe(false);
  });
});

describe("architecture: knows no app", () => {
  it("names no app in code or in the wrangler template", () => {
    for (const [file, source] of allSource) {
      expect(source, file).not.toMatch(/studyatrium|mowdeck/i);
    }
    expect(JSON.stringify(wrangler)).not.toMatch(/studyatrium|mowdeck/i);
  });

  it("never branches on an app id", () => {
    for (const [file, source] of allSource) {
      expect(source, file).not.toMatch(/(?<!typeof\s)\b(?:appId|app_id|app)\s*(?:===|!==|==)\s*["'`]/);
    }
  });
});

describe("architecture: nothing is stored or printed", () => {
  it("uses no storage API and no console", () => {
    for (const [file, source] of allSource) {
      expect(source, file).not.toMatch(
        /\bcaches\b|KVNamespace|DurableObject|D1Database|R2Bucket|AnalyticsEngine|localStorage|sessionStorage|indexedDB/,
      );
      expect(source, file).not.toMatch(/\bconsole\./);
    }
  });

  it("never reads a request value into anything but the limiter hash", () => {
    // The one place an address is read is the entry point; everything else gets it through a port.
    for (const [file, source] of allSource) {
      if (!file.endsWith("/src/index.ts")) {
        expect(source, file).not.toMatch(/cf-connecting-ip|x-forwarded-for|true-client-ip/i);
      }
    }
  });
});
