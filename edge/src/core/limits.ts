// Keys under which the limiters count. A key is the only thing a limiter ever sees, and the limiter
// is a Cloudflare service that holds its counters for a time this code does not control. So a key is
// never a raw address: it is a keyed hash made by the KeyHasher port, whose secret only the Worker
// holds (ADR 0001 section 10, claim E1).

import { ipCountingUnit } from "./client-address.js";
import type { KeyHasher } from "./ports.js";
import type { LimiterName } from "./routes.js";

/** One rate limit: `limit` requests per `periodSeconds` per client (an IPv4 address or an IPv6 /64) and per Cloudflare location. */
export interface LimitRule {
  /** Name of the Workers Rate Limiting binding that counts it (edge/wrangler.json, `ratelimits`). */
  binding: string;
  limit: number;
  /** The binding supports only 10 or 60. */
  periodSeconds: 10 | 60;
}

/**
 * The one place the limits are written down. The wrangler `ratelimits` entries must equal this (a
 * test pins the template), and the 429 `Retry-After` is the window from here. Routes name a limiter
 * in routes.ts: both authorize methods share `authorize`, so the authorize page and the form together
 * get 10 a minute.
 */
export const LIMIT_POLICY: Readonly<Record<LimiterName, LimitRule>> = {
  authorize: { binding: "RL_AUTHORIZE", limit: 10, periodSeconds: 60 },
  // One callback per linking attempt; its own budget so it does not eat the authorize one.
  callback: { binding: "RL_CALLBACK", limit: 10, periodSeconds: 60 },
  token: { binding: "RL_TOKEN", limit: 60, periodSeconds: 60 },
  // The page loads a stylesheet, fonts and an icon: a handful per visit.
  static: { binding: "RL_STATIC", limit: 60, periodSeconds: 60 },
  health: { binding: "RL_HEALTH", limit: 30, periodSeconds: 60 },
};

/**
 * Per-client key: a keyed hash of the limiter name and the counting unit of the address (an IPv4
 * address itself, an IPv6 address as its /64, see client-address.ts). The limiter name keeps the key
 * spaces apart, so one client has an independent budget per route group. The raw address is never
 * handed to a limiter.
 */
export function ipLimitKey(hasher: KeyHasher, limiter: LimiterName, clientAddress: string | null): Promise<string> {
  return hasher.hash("ip", [limiter, clientAddress === null ? "unknown" : ipCountingUnit(clientAddress)]);
}
