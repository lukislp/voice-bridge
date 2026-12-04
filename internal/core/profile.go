package core

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// The instance profile of ADR 0001, section 3: reviewed configuration, built into the
// instance's binary. It holds no user data and no secret. Everything app-specific that the
// generic code needs comes from here.

// ErrProfile means a profile is malformed or breaks a rule.
var ErrProfile = errors.New("core: invalid profile")

// PlatformAlexa is the only assistant platform of v1.
const PlatformAlexa = "alexa"

// Client authentication methods at the token endpoint.
const (
	ClientAuthBasic = "basic"
	ClientAuthBody  = "body"
)

// Names of the server paths of a profile.
const (
	PathConnect    = "connect"
	PathClientInfo = "client_info"
	PathExchange   = "exchange"
	PathWhoAmI     = "whoami"
	PathVersion    = "version"
)

var serverPathNames = []string{PathConnect, PathClientInfo, PathExchange, PathWhoAmI, PathVersion}

// clientIDPlaceholder is replaced by the server client id in a server path.
const clientIDPlaceholder = "{client_id}"

// Profile is a parsed and validated instance profile.
type Profile struct {
	AppID           string           `json:"app_id"`
	Platform        string           `json:"platform"`
	DisplayName     string           `json:"display_name"`
	SkillID         string           `json:"skill_id"`
	LinkHost        string           `json:"link_host"`
	Alexa           AssistantProfile `json:"alexa"`
	Server          ServerProfile    `json:"server"`
	Locales         LocaleProfile    `json:"locales"`
	DefaultTimeZone string           `json:"default_time_zone"`
	Timeouts        TimeoutProfile   `json:"timeouts"`
}

// AssistantProfile is the assistant's side of account linking.
type AssistantProfile struct {
	// ClientID is the client id the assistant sends; public.
	ClientID string `json:"client_id"`
	// RedirectURIs are the assistant's redirect URLs, matched exactly.
	RedirectURIs []string `json:"redirect_uris"`
	// ClientAuth is how the assistant authenticates at the token endpoint: basic or body.
	ClientAuth string `json:"client_auth"`
}

// ServerProfile describes the user's servers.
type ServerProfile struct {
	// ClientID is the built-in OAuth client on every server.
	ClientID string `json:"client_id"`
	// Paths maps the path names to paths; "{client_id}" is replaced by ClientID.
	Paths map[string]string `json:"paths"`
	// APIKeyHeader is the header that carries the API key.
	APIKeyHeader string `json:"api_key_header"`
	// Ports lists the allowed ports.
	Ports []int `json:"ports"`
	// Hosts holds optional allow and deny lists of host suffixes.
	Hosts HostLists `json:"hosts"`
	// MaxOriginLength caps the origin.
	MaxOriginLength int `json:"max_origin_length"`
}

// HostLists are host suffix lists.
type HostLists struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
}

// LocaleProfile lists the supported locales and the fallback.
type LocaleProfile struct {
	Supported []string `json:"supported"`
	Fallback  string   `json:"fallback"`
}

// TimeoutProfile holds the time budgets in milliseconds (ADR 0001, sections 6 and 9.3).
type TimeoutProfile struct {
	// ServerCallMS bounds one call to a user's server.
	ServerCallMS int `json:"server_call_ms"`
	// RequestBudgetMS bounds one skill request.
	RequestBudgetMS int `json:"request_budget_ms"`
	// RefreshBudgetMS bounds the joint server calls of a refresh.
	RefreshBudgetMS int `json:"refresh_budget_ms"`
	// TokenDeadlineMS bounds one call of the token endpoint.
	TokenDeadlineMS int `json:"token_deadline_ms"`
	// LinkBudgetMS bounds one request of the link page (the authorize submit and the callback), key
	// load included. It stays below the link function's own timeout, so the function answers with
	// its own error page instead of being cut off.
	LinkBudgetMS int `json:"link_budget_ms"`
}

// Bounds of the profile's values.
const (
	maxDisplayName    = 64
	maxClientIDLen    = 128
	maxServerPath     = 256
	maxPorts          = 8
	maxHostListLen    = 64
	minOriginCap      = 16
	maxOriginCap      = 512
	maxLocales        = 32
	maxHeaderNameLen  = 64
	maxTokenDeadline  = 4500 // the assistant waits 4.5 s for the token endpoint
	maxRequestBudget  = 7500 // the assistant waits about 8 s for a skill response
	maxLinkBudget     = 9000 // below the link function's longest timeout (10 s, infra)
	minTimeoutMS      = 50
	maxProfileBytes   = 64 << 10
	maxRedirectURILen = 512
)

// ParseProfile decodes and validates a profile. Unknown members are refused.
func ParseProfile(data []byte) (*Profile, error) {
	if len(data) > maxProfileBytes {
		return nil, fmt.Errorf("%w: too large", ErrProfile)
	}
	var p Profile
	if !decodeSingleObject(data, &p, true) {
		return nil, fmt.Errorf("%w: not a profile object", ErrProfile)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

func profileErr(what string) error { return fmt.Errorf("%w: %s", ErrProfile, what) }

// Validate checks every rule of a profile.
func (p *Profile) Validate() error {
	if !isIdent(p.AppID, maxAppIDLen) {
		return profileErr("app_id")
	}
	if p.Platform != PlatformAlexa {
		return profileErr("platform")
	}
	if p.DisplayName == "" || len(p.DisplayName) > maxDisplayName || !utf8.ValidString(p.DisplayName) || strings.ContainsAny(p.DisplayName, "<>&\"'\x00\r\n") {
		return profileErr("display_name")
	}
	if !isPrintableASCII(p.SkillID, maxSkillIDLen) {
		return profileErr("skill_id")
	}
	if _, ok := checkHostName(p.LinkHost); !ok {
		return profileErr("link_host")
	}
	if err := p.Alexa.validate(); err != nil {
		return err
	}
	if err := p.Server.validate(); err != nil {
		return err
	}
	if len(p.Locales.Supported) == 0 || len(p.Locales.Supported) > maxLocales {
		return profileErr("locales.supported")
	}
	fallbackOK := false
	for _, l := range p.Locales.Supported {
		if !ValidLocale(l) {
			return profileErr("locales.supported")
		}
		if l == p.Locales.Fallback {
			fallbackOK = true
		}
	}
	if !fallbackOK {
		return profileErr("locales.fallback")
	}
	if p.DefaultTimeZone == "" || !ValidTimeZoneName(p.DefaultTimeZone) {
		return profileErr("default_time_zone")
	}
	return p.Timeouts.validate()
}

func (a AssistantProfile) validate() error {
	if !isPrintableASCII(a.ClientID, maxClientIDLen) {
		return profileErr("alexa.client_id")
	}
	if len(a.RedirectURIs) == 0 || len(a.RedirectURIs) > MaxRedirectURIs {
		return profileErr("alexa.redirect_uris")
	}
	seen := map[string]bool{}
	for _, raw := range a.RedirectURIs {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > maxRedirectURILen || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			u.Fragment != "" || u.RawQuery != "" || !isPrintableASCII(raw, maxRedirectURILen) || seen[raw] {
			return profileErr("alexa.redirect_uris")
		}
		seen[raw] = true
	}
	if a.ClientAuth != ClientAuthBasic && a.ClientAuth != ClientAuthBody {
		return profileErr("alexa.client_auth")
	}
	return nil
}

func (s ServerProfile) validate() error {
	if !isIdent(s.ClientID, maxClientIDLen) {
		return profileErr("server.client_id")
	}
	if len(s.Paths) != len(serverPathNames) {
		return profileErr("server.paths")
	}
	for _, name := range serverPathNames {
		path, ok := s.Paths[name]
		if !ok || !ValidServerPath(strings.ReplaceAll(path, clientIDPlaceholder, s.ClientID)) {
			return profileErr("server.paths." + name)
		}
	}
	if !isHeaderToken(s.APIKeyHeader) {
		return profileErr("server.api_key_header")
	}
	if len(s.Ports) == 0 || len(s.Ports) > maxPorts {
		return profileErr("server.ports")
	}
	seen := map[int]bool{}
	for _, port := range s.Ports {
		if port < 1 || port > 65535 || seen[port] {
			return profileErr("server.ports")
		}
		seen[port] = true
	}
	for _, list := range [][]string{s.Hosts.Allow, s.Hosts.Deny} {
		if len(list) > maxHostListLen {
			return profileErr("server.hosts")
		}
		for _, h := range list {
			if !validHostSuffix(h) {
				return profileErr("server.hosts")
			}
		}
	}
	if s.MaxOriginLength < minOriginCap || s.MaxOriginLength > maxOriginCap {
		return profileErr("server.max_origin_length")
	}
	return nil
}

func (t TimeoutProfile) validate() error {
	switch {
	case t.ServerCallMS < minTimeoutMS || t.ServerCallMS > t.RequestBudgetMS:
		return profileErr("timeouts.server_call_ms")
	case t.RequestBudgetMS > maxRequestBudget:
		return profileErr("timeouts.request_budget_ms")
	case t.RefreshBudgetMS < minTimeoutMS || t.RefreshBudgetMS >= t.TokenDeadlineMS:
		return profileErr("timeouts.refresh_budget_ms")
	case t.TokenDeadlineMS > maxTokenDeadline:
		return profileErr("timeouts.token_deadline_ms")
	case t.LinkBudgetMS < t.ServerCallMS || t.LinkBudgetMS > maxLinkBudget:
		return profileErr("timeouts.link_budget_ms")
	}
	return nil
}

// validHostSuffix reports whether s is one or more host labels.
func validHostSuffix(s string) bool {
	if s == "" || len(s) > maxHostLen {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if l == "" || len(l) > maxLabelLen || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// isHeaderToken reports whether s is an HTTP header name (RFC 9110 token) of 1..64 characters.
func isHeaderToken(s string) bool {
	if s == "" || len(s) > maxHeaderNameLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// ValidServerPath reports whether p is a path a skill or the profile may call on a user's
// server: it starts with '/', has at most 256 characters of [A-Za-z0-9-._~/], no empty
// segment after the first slash and no "." or ".." segment. Queries travel separately.
func ValidServerPath(p string) bool {
	if p == "" || p[0] != '/' || len(p) > maxServerPath {
		return false
	}
	if p == "/" {
		return true
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') &&
				c != '-' && c != '.' && c != '_' && c != '~' {
				return false
			}
		}
	}
	return true
}

// Instance returns the instance every token of this profile is bound to.
func (p *Profile) Instance() Instance { return Instance{AppID: p.AppID, SkillID: p.SkillID} }

// AddressPolicy returns the server address rules of the profile.
func (p *Profile) AddressPolicy() AddressPolicy {
	return AddressPolicy{Ports: p.Server.Ports, Allow: p.Server.Hosts.Allow, Deny: p.Server.Hosts.Deny,
		MaxOriginLength: p.Server.MaxOriginLength}
}

// ServerPath returns a server path by name with the client id filled in.
func (p *Profile) ServerPath(name string) string {
	return strings.ReplaceAll(p.Server.Paths[name], clientIDPlaceholder, p.Server.ClientID)
}

// RedirectIndex returns the index of uri among the assistant's redirect URIs (exact match).
func (p *Profile) RedirectIndex(uri string) (int, bool) {
	for i, u := range p.Alexa.RedirectURIs {
		if u == uri {
			return i, true
		}
	}
	return 0, false
}

// RedirectURI returns the redirect URI at index i.
func (p *Profile) RedirectURI(i int) (string, bool) {
	if i < 0 || i >= len(p.Alexa.RedirectURIs) {
		return "", false
	}
	return p.Alexa.RedirectURIs[i], true
}

// ClientIDMatches compares a presented client id with the profile's in constant time.
func (p *Profile) ClientIDMatches(presented string) bool {
	return subtle.ConstantTimeCompare([]byte(presented), []byte(p.Alexa.ClientID)) == 1
}

// Duration converts a millisecond budget.
func Duration(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }

// CallbackURL returns the callback URL of the link host.
func (p *Profile) CallbackURL() string { return "https://" + p.LinkHost + "/oauth/callback" }

// AuthorizeURL returns the authorize URL of the link host.
func (p *Profile) AuthorizeURL() string { return "https://" + p.LinkHost + "/oauth/authorize" }
