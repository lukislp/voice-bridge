import type { AppConfig, LimitPeriodSeconds } from "./types.js";
import { REGION } from "./types.js";

/** Thrown for a configuration that cannot work. The message lists every problem found. */
export class ConfigError extends Error {
  constructor(problems: readonly string[]) {
    super(`invalid worker configuration: ${problems.join("; ")}`);
    this.name = "ConfigError";
  }
}

const APP_ID = /^[a-z0-9][a-z0-9-]{0,62}$/;
const DEFAULT_TIMEOUT_MS = 10_000;
const LIMITERS = ["authorize", "token", "health"] as const;

type Raw = Record<string, unknown>;

function isRecord(value: unknown): value is Raw {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/**
 * The origin must be the function URL of the one region: a signed request goes nowhere else. A
 * mistyped or foreign host is a deployment error, not something to sign for.
 */
function parseLinkOrigin(value: unknown, problems: string[]): string {
  if (typeof value !== "string") {
    problems.push("link_origin must be a string");
    return "";
  }
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    problems.push("link_origin is not a URL");
    return "";
  }
  if (url.protocol !== "https:" || url.pathname !== "/" || url.search !== "" || url.hash !== "" || url.port !== "") {
    problems.push("link_origin must be an https origin without port, path or query");
    return "";
  }
  if (url.username !== "" || url.password !== "") {
    problems.push("link_origin must not carry credentials");
    return "";
  }
  if (!new RegExp(`^[a-z0-9]{8,64}\\.lambda-url\\.${REGION}\\.on\\.aws$`).test(url.hostname)) {
    problems.push(`link_origin must be a Lambda function URL of ${REGION} (https://<id>.lambda-url.${REGION}.on.aws)`);
    return "";
  }
  return url.origin;
}

function parsePeriod(value: unknown, label: string, problems: string[]): LimitPeriodSeconds {
  if (value === 10 || value === 60) {
    return value;
  }
  problems.push(`${label} must be 10 or 60 (the periods the rate limiting binding supports)`);
  return 60;
}

function parseTimeout(value: unknown, problems: string[]): number {
  if (value === undefined) {
    return DEFAULT_TIMEOUT_MS;
  }
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1000 || value > 25_000) {
    problems.push("upstream_timeout_ms must be an integer from 1000 to 25000");
    return DEFAULT_TIMEOUT_MS;
  }
  return value;
}

/**
 * Validates the per-deployment configuration. The shape is documented in edge/README.md. The input
 * may be the parsed object or its JSON text, so both a wrangler var and a secret work.
 */
export function parseConfig(input: unknown): AppConfig {
  const problems: string[] = [];
  let raw: unknown = input;
  if (typeof input === "string") {
    try {
      raw = JSON.parse(input);
    } catch {
      throw new ConfigError(["APP_CONFIG is not valid JSON"]);
    }
  }
  if (!isRecord(raw)) {
    throw new ConfigError(["APP_CONFIG is missing or not an object"]);
  }

  const appId = raw.app_id;
  if (typeof appId !== "string" || !APP_ID.test(appId)) {
    problems.push("app_id must be 1 to 63 characters of a-z, 0-9 and -");
  }
  if (raw.region !== REGION) {
    problems.push(`region must be ${REGION}`);
  }
  const linkOrigin = parseLinkOrigin(raw.link_origin, problems);

  const periods = raw.limit_periods;
  const parsed = { authorize: 60, token: 60, health: 60 } as Record<(typeof LIMITERS)[number], LimitPeriodSeconds>;
  if (!isRecord(periods)) {
    problems.push("limit_periods must hold authorize, token and health");
  } else {
    for (const name of LIMITERS) {
      parsed[name] = parsePeriod(periods[name], `limit_periods.${name}`, problems);
    }
  }
  const upstreamTimeoutMs = parseTimeout(raw.upstream_timeout_ms, problems);

  if (problems.length > 0 || typeof appId !== "string") {
    throw new ConfigError(problems);
  }
  return { appId, region: REGION, linkOrigin, limitPeriods: parsed, upstreamTimeoutMs };
}
