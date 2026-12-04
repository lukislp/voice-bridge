package core

// SameOriginSubmit reports whether a browser form post comes from the link page itself (ADR
// 0001, section 6, step 3). origin is the request's Origin header and fetchSite its
// Sec-Fetch-Site header, both as the edge forwards them. A browser sends Origin on every
// cross-origin and every POST request, so a present Origin must be exactly the link host's
// origin; only when there is none does a same-origin Sec-Fetch-Site count. Anything else,
// including the literal "null", is refused, so a foreign page cannot make a browser submit an
// attacker's assistant state with a victim's server address.
func SameOriginSubmit(linkHost, origin, fetchSite string) bool {
	if origin != "" {
		return origin == "https://"+linkHost
	}
	return fetchSite == "same-origin"
}
