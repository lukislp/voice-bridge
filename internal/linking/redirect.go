package linking

import (
	"net/url"
	"strings"

	"github.com/lukislp/voice-bridge/internal/core"
)

// ValidRedirect reports whether loc is a redirect target the linking flow may produce. It is
// the HTTP adapter's last check before it sets a Location header, so a bug elsewhere cannot
// turn the bridge into an open redirector. It accepts only:
//
//   - one of the profile's assistant redirect URIs followed by "?" and a query, or
//   - the connect page of a user's server: https, no user info, no fragment, an origin that
//     passes core.ParseOrigin and the profile's address policy, and the profile's connect path.
func (s *Service) ValidRedirect(loc string) bool {
	if loc == "" || len(loc) > maxRedirectChars {
		return false
	}
	for i := 0; i < len(loc); i++ {
		if loc[i] < '!' || loc[i] > '~' {
			return false // no space, no control character, nothing outside ASCII
		}
	}
	for _, uri := range s.cfg.Profile.Alexa.RedirectURIs {
		if rest, ok := strings.CutPrefix(loc, uri+"?"); ok && !strings.Contains(rest, "#") {
			return true
		}
	}
	u, err := url.Parse(loc)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawFragment != "" ||
		strings.Contains(loc, "#") || u.RawPath != "" {
		return false
	}
	origin, err := core.ParseOrigin("https://" + u.Host)
	if err != nil || s.cfg.Profile.AddressPolicy().Check(origin) != nil {
		return false
	}
	return u.Path == s.cfg.Profile.ServerPath(core.PathConnect)
}

// maxRedirectChars bounds a redirect target: a connect URL carries a sealed state of at most
// 2,048 characters plus its other parameters.
const maxRedirectChars = 4096
