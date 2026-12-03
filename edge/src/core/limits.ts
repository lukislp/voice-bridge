// Keys under which the limiters count. A key is the only thing a limiter ever sees, and the limiter
// is a Cloudflare service that holds its counters for a time this code does not control. So a key is
// never a raw address: it is a keyed hash made by the KeyHasher port, whose secret only the Worker
// holds (ADR 0001 section 10, claim E1).

import type { KeyHasher } from "./ports.js";
import type { LimiterName } from "./routes.js";

/**
 * Per-IP key: a keyed hash of the limiter name and the address. The limiter name keeps the key
 * spaces apart, so one address has an independent budget per route group. The raw address is never
 * handed to a limiter.
 */
export function ipLimitKey(hasher: KeyHasher, limiter: LimiterName, clientAddress: string | null): Promise<string> {
  return hasher.hash("ip", [limiter, clientAddress ?? "unknown"]);
}
