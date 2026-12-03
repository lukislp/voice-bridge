// The Cloudflare WAF custom rule that fronts the Worker, written as text. Nothing here runs in the
// Worker: the owner pastes the result into the dashboard (docs/ops/cloudflare-setup.md, section 4),
// and a test compares the document with what this module makes from the route table, so the two
// cannot drift apart.

import type { SurfaceEntry } from "./routes.js";

function quote(value: string): string {
  return `"${value}"`;
}

function methodTest(methods: readonly string[]): string {
  const [only] = methods;
  return methods.length === 1 && only !== undefined
    ? `http.request.method eq ${quote(only)}`
    : `http.request.method in {${methods.map(quote).join(" ")}}`;
}

function clause(entry: SurfaceEntry): string {
  const path = entry.prefix
    ? `starts_with(http.request.uri.path, ${quote(entry.path)})`
    : `http.request.uri.path eq ${quote(entry.path)}`;
  return `(${path} and ${methodTest(entry.methods)})`;
}

/** One line of the surface list in the document, for example `GET, POST /oauth/authorize`. */
export function surfaceLine(entry: SurfaceEntry): string {
  return `${entry.methods.join(", ")} ${entry.prefix ? `${entry.path}*` : entry.path}`;
}

/**
 * The expression of the block rule: every request to `host` that is not one of the listed path and
 * method pairs. Request paths are matched exactly, so a trailing slash or another case is blocked
 * (the Worker would answer 404 for them anyway).
 */
export function wafExpression(host: string, surface: readonly SurfaceEntry[]): string {
  const clauses = surface.map((entry, index) => `${index === 0 ? "  " : "  or "}${clause(entry)}`);
  return [`http.host eq ${quote(host)} and not (`, ...clauses, ")"].join("\n");
}
