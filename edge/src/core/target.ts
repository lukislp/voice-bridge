// The path and query the function is asked for. Built by the Worker, never copied as text.

import type { Route } from "./routes.js";

/** RFC 3986 percent-encoding as AWS defines it. */
function encodeRfc3986(text: string): string {
  return encodeURIComponent(text).replace(/[!'()*]/g, (char) => `%${char.charCodeAt(0).toString(16).toUpperCase()}`);
}

/**
 * Path plus, for the two routes that need it, the query string. The query is rebuilt pair by pair in
 * the order received, every name and value encoded the way SigV4 encodes it: a `+` or a lenient
 * escape in the original can then never make the signed form and the sent form differ. Routes that
 * carry their parameters in a form body or in no parameter at all drop the query string; so does
 * every route for the client's tracking parameters (there are none to carry).
 */
export function upstreamTarget(route: Route, path: string, query: URLSearchParams): string {
  if (!route.forwardQuery) {
    return path;
  }
  const pairs = [...query.entries()].map(([name, value]) => `${encodeRfc3986(name)}=${encodeRfc3986(value)}`);
  return pairs.length === 0 ? path : `${path}?${pairs.join("&")}`;
}
