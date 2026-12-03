// The page language the Worker passes on. The link function picks the language of its pages from
// `Accept-Language`, but the Worker forwards no client header by name. It forwards one normalised
// language tag instead: a bare tag from the list below, never the raw header, so the header cannot
// carry anything else (a fingerprint of the client's language list included).

/**
 * The languages the link function has page texts for. The source of truth is `language` in
 * texts.go in the link function's httpserver package (the path is in edge/test/language.test.ts,
 * which reads that file and fails when this list drifts from it). The function falls back to English when it gets no tag.
 */
export const SUPPORTED_PAGE_LANGUAGES: readonly string[] = ["de", "en"];

/** Longest `Accept-Language` value looked at. A real browser header is well below 100 characters. */
export const MAX_ACCEPT_LANGUAGE_LENGTH = 256;

/** Most list entries looked at. */
const MAX_ENTRIES = 24;

const LANGUAGE_RANGE = /^[A-Za-z]{1,8}(?:-[A-Za-z0-9]{1,8}){0,7}$/;
const QUALITY = /^q=(0(?:\.\d{0,3})?|1(?:\.0{0,3})?)$/i;

/**
 * The best supported language of an `Accept-Language` value as a bare lower-case tag (`de-AT` gives
 * `de`), or null when nothing matches. The highest q-value wins and the earlier entry wins a tie;
 * `q=0`, a malformed entry and the wildcard `*` (no preference) are ignored. An absent or oversized
 * value gives null.
 */
export function normalizeLanguage(value: string | null): string | null {
  if (value === null || value.length > MAX_ACCEPT_LANGUAGE_LENGTH) {
    return null;
  }
  let best: string | null = null;
  let bestQuality = 0;
  for (const entry of value.split(",").slice(0, MAX_ENTRIES)) {
    const [range, ...params] = entry.split(";").map((part) => part.trim());
    if (range === undefined || !LANGUAGE_RANGE.test(range)) {
      continue;
    }
    let quality = 1;
    if (params.length > 0) {
      const match = params.length === 1 ? QUALITY.exec(params[0] ?? "") : null;
      if (match?.[1] === undefined) {
        continue;
      }
      quality = Number(match[1]);
    }
    const primary = (range.split("-")[0] ?? "").toLowerCase();
    if (quality > bestQuality && SUPPORTED_PAGE_LANGUAGES.includes(primary)) {
      best = primary;
      bestQuality = quality;
    }
  }
  return best;
}
