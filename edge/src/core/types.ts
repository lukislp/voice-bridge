// Shared vocabulary of the edge Worker. Mirrors ADR 0001 sections 6, 7, 10 and 12.

export type LimitPeriodSeconds = 10 | 60;

/** The one region of a voice-bridge instance (ADR 0001 section 12). */
export const REGION = "eu-west-1";

/**
 * Longest total time the Worker waits for the token endpoint. Amazon gives the endpoint 4.5 s
 * (ADR 0001 section 6); the link function's own deadline is 4 s. The Worker gives up shortly after
 * that and answers 503 itself, 200 ms before Amazon would.
 */
export const TOKEN_TIMEOUT_CAP_MS = 4300;

/** Most characters of the query string forwarded to the function (authorize and callback). */
export const MAX_QUERY_CHARS = 8192;

/** Largest function answer the Worker buffers. The address page, a font or the icon fit easily. */
export const MAX_UPSTREAM_BODY_BYTES = 1024 * 1024;

/** Everything that differs per deployed Worker. Parsed and validated by parseConfig. */
export interface AppConfig {
  appId: string;
  region: typeof REGION;
  /** Origin of the link function URL, for example https://abc.lambda-url.eu-west-1.on.aws. */
  linkOrigin: string;
  /** Window of each limiter binding. The counts live in the binding itself. */
  limitPeriods: {
    authorize: LimitPeriodSeconds;
    token: LimitPeriodSeconds;
    health: LimitPeriodSeconds;
  };
  /** Deadline for every route except the token route, which has its own lower cap. */
  upstreamTimeoutMs: number;
}
