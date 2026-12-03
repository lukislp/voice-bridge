import { ConfigError, parseConfig } from "../core/config.js";
import { selectCredentials } from "../core/credentials.js";
import type { CredentialFingerprint, KeyHasher, Limiters, RateLimiter } from "../core/ports.js";
import type { AppConfig } from "../core/types.js";
import { createCredentialFingerprint } from "./fingerprint.js";
import { createKeyHasher, MIN_SECRET_LENGTH } from "./keyed-hash.js";
import type { Credentials } from "./sigv4.js";

/** The bindings of one deployed Worker. Everything per app arrives through this object. */
export interface Env {
  /** Per-app configuration (wrangler var). See edge/README.md. */
  APP_CONFIG: unknown;
  /** The signing credential in one secret: JSON `{"access_key_id": "...", "secret_access_key": "..."}`. */
  AWS_CREDENTIALS?: string;
  /** Legacy names. Declared only so that their presence can be refused; they are never read. */
  AWS_ACCESS_KEY_ID?: string;
  AWS_SECRET_ACCESS_KEY?: string;
  AWS_SESSION_TOKEN?: string;
  /** Secret of the keyed hash behind every rate limit key (edge/README.md, secrets). */
  RATE_LIMIT_KEY_SECRET: string;
  /** Rate limiting bindings; their counts and windows are set in the wrangler configuration. */
  RL_AUTHORIZE: RateLimiter;
  RL_CALLBACK: RateLimiter;
  RL_TOKEN: RateLimiter;
  RL_STATIC: RateLimiter;
  RL_HEALTH: RateLimiter;
}

export interface Runtime {
  config: AppConfig;
  limiters: Limiters;
  credentials: Credentials;
  credentialFingerprint: CredentialFingerprint;
  keyHasher: KeyHasher;
}

const LEGACY_SECRETS = ["AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"] as const;

function isLimiter(value: unknown): value is RateLimiter {
  return typeof value === "object" && value !== null && typeof (value as RateLimiter).limit === "function";
}

/** Checks every binding once. A missing or malformed one is a deployment error, named plainly. */
export function loadRuntime(env: Env): Runtime {
  const problems: string[] = [];
  let config: AppConfig | undefined;
  try {
    config = parseConfig(env.APP_CONFIG);
  } catch (error) {
    problems.push(error instanceof Error ? error.message : "APP_CONFIG is invalid");
  }

  const selection = selectCredentials({
    combined: env.AWS_CREDENTIALS,
    legacyPresent: LEGACY_SECRETS.filter((name) => env[name] !== undefined),
  });
  if (!selection.ok) {
    problems.push(...selection.problems);
  }
  if (typeof env.RATE_LIMIT_KEY_SECRET !== "string" || env.RATE_LIMIT_KEY_SECRET.length < MIN_SECRET_LENGTH) {
    problems.push(`secret RATE_LIMIT_KEY_SECRET is missing or shorter than ${String(MIN_SECRET_LENGTH)} characters`);
  }
  for (const name of ["RL_AUTHORIZE", "RL_CALLBACK", "RL_TOKEN", "RL_STATIC", "RL_HEALTH"] as const) {
    if (!isLimiter(env[name])) {
      problems.push(`rate limiting binding ${name} is missing`);
    }
  }
  if (problems.length > 0 || config === undefined || !selection.ok) {
    throw new ConfigError(problems);
  }

  const credentials: Credentials = selection.credentials;
  return {
    config,
    credentials,
    credentialFingerprint: createCredentialFingerprint(credentials.accessKeyId),
    keyHasher: createKeyHasher(env.RATE_LIMIT_KEY_SECRET),
    limiters: {
      authorize: env.RL_AUTHORIZE,
      callback: env.RL_CALLBACK,
      token: env.RL_TOKEN,
      static: env.RL_STATIC,
      health: env.RL_HEALTH,
    },
  };
}
