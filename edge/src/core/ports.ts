import type { LimiterName } from "./routes.js";

/** A counter keyed by string. Same shape as the platform's rate limiting binding. */
export interface RateLimiter {
  limit(options: { key: string }): Promise<{ success: boolean }>;
}

/**
 * Turns a value that identifies someone (an address) into an opaque limiter key. The adapter holds
 * the secret; the same input always gives the same key while the secret stays.
 */
export interface KeyHasher {
  hash(domain: "ip", parts: readonly string[]): Promise<string>;
}

/**
 * Names the access key the Worker signs with, as a short public fingerprint (never the key, never
 * the secret). The adapter holds the access key id; `/healthz` shows the result.
 */
export type CredentialFingerprint = () => Promise<string>;

export type Limiters = Record<LimiterName, RateLimiter>;

/** A request to the link function, before it is signed by the adapter. */
export interface UpstreamRequest {
  region: string;
  origin: string;
  /** Path and, for two routes, the normalised query string. */
  target: string;
  method: "GET" | "POST";
  /** Already reduced to what the header policy builds. */
  headers: Headers;
  body: Uint8Array | null;
  timeoutMs: number;
}

export type UpstreamResult =
  | { kind: "response"; status: number; headers: Headers; body: Uint8Array }
  | { kind: "timeout" }
  /** The connection failed, the answer was too large, or signing failed. */
  | { kind: "network_error" };

export interface Upstream {
  send(request: UpstreamRequest): Promise<UpstreamResult>;
}

export interface Deps {
  limiters: Limiters;
  /** Makes every limiter key. No limiter ever sees a raw address. */
  keyHasher: KeyHasher;
  upstream: Upstream;
  /** Fingerprint of the access key in use, shown by the edge `/healthz`. */
  credentialFingerprint: CredentialFingerprint;
  /** The address of the caller, used only as a limiter key. Null when the platform gave none. */
  clientAddress(request: Request): string | null;
}
