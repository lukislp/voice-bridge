import { readCapped } from "../core/body.js";
import type { Upstream, UpstreamRequest, UpstreamResult } from "../core/ports.js";
import { MAX_UPSTREAM_BODY_BYTES } from "../core/types.js";
import { signRequest, type Credentials } from "./sigv4.js";

/** The service name SigV4 uses for function URLs. */
const SIGNING_SERVICE = "lambda";

export interface UpstreamDeps {
  credentials: Credentials;
  fetchImpl: (input: Request) => Promise<Response>;
  now: () => Date;
}

function isAbort(error: unknown): boolean {
  return error instanceof DOMException && (error.name === "TimeoutError" || error.name === "AbortError");
}

/**
 * Sends one signed request to the link function URL. There is one region and no second attempt: a
 * failed token or authorize call is not repeated, because the Worker cannot know whether the
 * function ran. Redirects are returned as they are (`manual`), never followed.
 */
export function createUpstream(deps: UpstreamDeps): Upstream {
  return {
    async send(request: UpstreamRequest): Promise<UpstreamResult> {
      const url = new URL(request.target, request.origin);
      const body = request.body ?? new Uint8Array(0);
      let headers: Headers;
      try {
        headers = await signRequest({
          method: request.method,
          url,
          headers: request.headers,
          body,
          region: request.region,
          service: SIGNING_SERVICE,
          credentials: deps.credentials,
          now: deps.now(),
          contentSha256Header: true,
        });
      } catch {
        // Signing failed before anything was sent.
        return { kind: "network_error" };
      }
      headers.delete("host");

      try {
        const response = await deps.fetchImpl(
          new Request(url, {
            method: request.method,
            headers,
            body: request.method === "POST" ? body : null,
            redirect: "manual",
            signal: AbortSignal.timeout(request.timeoutMs),
          }),
        );
        const read = await readCapped(response.body, MAX_UPSTREAM_BODY_BYTES);
        if (!read.ok) {
          return { kind: "network_error" };
        }
        return { kind: "response", status: response.status, headers: response.headers, body: read.bytes };
      } catch (error) {
        return { kind: isAbort(error) ? "timeout" : "network_error" };
      }
    },
  };
}
