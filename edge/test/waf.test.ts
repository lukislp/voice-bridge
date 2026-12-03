import { describe, expect, it } from "vitest";
import { matchRoute, publicSurface } from "../src/core/routes.js";
import { surfaceLine, wafExpression } from "../src/core/waf.js";

// The runbook is the document under test: the WAF rule the owner pastes must be the one the route table
// implies. The host is a test value; the code knows no app.
const docs = import.meta.glob("../../docs/ops/cloudflare-setup.md", { query: "?raw", import: "default", eager: true });
const runbook = Object.values(docs)[0] ?? "";
const HOST = "voice.studyatrium.app";

function block(name: string): string[] {
  const match = new RegExp(`<!-- ${name}:begin -->\\n([\\s\\S]*?)\\n<!-- ${name}:end -->`).exec(runbook);
  expect(match, `marked block ${name} in docs/ops/cloudflare-setup.md`).not.toBeNull();
  return (match?.[1] ?? "").split("\n");
}

describe("public surface", () => {
  it("lists exactly the paths and methods the router answers, and nothing else", () => {
    const surface = publicSurface();
    expect(surface.map(surfaceLine)).toEqual([
      "GET, POST /oauth/authorize",
      "GET /oauth/callback",
      "POST /oauth/token",
      "GET /healthz",
      "GET /static/*",
    ]);
    for (const entry of surface) {
      const path = entry.prefix ? `${entry.path}x.css` : entry.path;
      for (const method of entry.methods) {
        expect(matchRoute(method, path).kind, `${method} ${path}`).toBe("match");
      }
    }
    expect(matchRoute("GET", "/oauth/authorize/").kind).toBe("not_found");
    expect(matchRoute("GET", "/").kind).toBe("not_found");
    expect(matchRoute("DELETE", "/oauth/token").kind).toBe("method_not_allowed");
  });
});

describe("WAF rule in docs/ops/cloudflare-setup.md", () => {
  it("documents the same path and method list as routes.ts", () => {
    const documented = block("waf-surface")
      .map((line) => /^- `(.+)`$/.exec(line)?.[1] ?? line)
      .sort();
    expect(documented).toEqual(publicSurface().map(surfaceLine).sort());
  });

  it("documents exactly the expression made from routes.ts", () => {
    const lines = block("waf-expression");
    expect(lines[0]).toBe("```text");
    expect(lines.at(-1)).toBe("```");
    expect(lines.slice(1, -1).join("\n")).toBe(wafExpression(HOST, publicSurface()));
  });

  it("blocks by default: the host test comes first and the allowed set is negated", () => {
    const expression = wafExpression(HOST, publicSurface());
    expect(expression.startsWith(`http.host eq "${HOST}" and not (`)).toBe(true);
    expect(expression).not.toMatch(/\bor\s+http\.host/);
  });
});
