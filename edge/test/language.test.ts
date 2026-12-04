import { describe, expect, it } from "vitest";
import { buildUpstreamHeaders } from "../src/core/headers.js";
import { MAX_ACCEPT_LANGUAGE_LENGTH, normalizeLanguage, SUPPORTED_PAGE_LANGUAGES } from "../src/core/language.js";
import { matchRoute } from "../src/core/routes.js";
import { OWN_ORIGIN } from "./helpers.js";

// The link function's page texts: the Go source of truth for the supported languages.
const goSource = import.meta.glob("../../internal/adapters/httpserver/texts.go", {
  query: "?raw",
  import: "default",
  eager: true,
});

describe("supported languages", () => {
  it("equal the languages of the link function (texts.go)", () => {
    const source = Object.values(goSource)[0];
    expect(source, "texts.go not found").toBeDefined();
    const body = /func language\([^)]*\) string \{([\s\S]*?)\n\}/.exec(source ?? "")?.[1] ?? "";
    const tags = [...body.matchAll(/(?:first == |return )"([a-z]+)"/g)].map((match) => match[1] ?? "");
    expect([...new Set(tags)].sort()).toEqual([...SUPPORTED_PAGE_LANGUAGES].sort());
  });
});

describe("normalizeLanguage", () => {
  it.each([
    ["de", "de"],
    ["DE", "de"],
    ["en", "en"],
    ["de-AT", "de"],
    ["en-GB,de;q=0.5", "en"],
    ["fr,de;q=0.8,en;q=0.9", "en"],
    ["fr, de;q=0.4, en;q=0.2", "de"],
    ["en;q=0.5, de;q=0.5", "en"],
    ["de;q=0, en;q=0.1", "en"],
    ["de; q=0.7 , fr", "de"],
    ["de-DE-u-co-phonebk", "de"],
  ])("%s -> %s", (value, expected) => {
    expect(normalizeLanguage(value)).toBe(expected);
  });

  it.each([
    [null],
    [""],
    ["*"],
    ["fr, ja;q=0.9, *;q=0.1"],
    ["fr-DE"],
    ["de;q=0"],
    ["de;q=2"],
    ["de;q=abc"],
    ["de;x=1"],
    ["<script>alert(1)</script>"],
    [",,,;;;,=="],
    ["d\u0000e"],
    ["german"],
    ["dee"],
  ])("garbage or no match %j -> nothing", (value) => {
    expect(normalizeLanguage(value)).toBeNull();
  });

  it("ignores an oversized header, even when it starts with a supported language", () => {
    const long = `de,${"fr,".repeat(MAX_ACCEPT_LANGUAGE_LENGTH)}`;
    expect(long.length).toBeGreaterThan(MAX_ACCEPT_LANGUAGE_LENGTH);
    expect(normalizeLanguage(long)).toBeNull();
    expect(normalizeLanguage("de".padEnd(MAX_ACCEPT_LANGUAGE_LENGTH, " "))).toBe("de");
  });

  it("looks at a bounded number of entries", () => {
    expect(normalizeLanguage(`${"xx,".repeat(40)}de`)).toBeNull();
  });
});

describe("forwarded only on the routes that render a page", () => {
  function route(method: string, path: string) {
    const match = matchRoute(method, path);
    if (match.kind !== "match") {
      throw new Error(`${method} ${path} is not a route`);
    }
    return match.route;
  }

  function sent(method: string, path: string, extra: Record<string, string> = {}): string | null {
    const result = buildUpstreamHeaders(
      route(method, path),
      new Headers({ "accept-language": "de-AT,en;q=0.5", "content-type": "application/x-www-form-urlencoded", origin: OWN_ORIGIN, ...extra }),
      OWN_ORIGIN,
    );
    if (!result.ok) {
      throw new Error("refused");
    }
    return result.headers.get("accept-language");
  }

  it.each([
    ["GET", "/oauth/authorize"],
    ["POST", "/oauth/authorize"],
    ["GET", "/oauth/callback"],
  ])("%s %s forwards the bare tag", (method, path) => {
    expect(sent(method, path)).toBe("de");
  });

  it.each([
    ["POST", "/oauth/token"],
    ["GET", "/healthz"],
    ["GET", "/static/x.css"],
  ])("%s %s forwards nothing", (method, path) => {
    expect(sent(method, path)).toBeNull();
  });

  it("forwards nothing when the client sent no supported language", () => {
    expect(sent("GET", "/oauth/authorize", { "accept-language": "fr,ja;q=0.5" })).toBeNull();
  });
});
