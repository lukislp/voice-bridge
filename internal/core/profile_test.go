package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const testProfileJSON = `{
  "app_id": "testapp",
  "platform": "alexa",
  "display_name": "Test App",
  "skill_id": "amzn1.ask.skill.test",
  "link_host": "voice.example.org",
  "alexa": {
    "client_id": "bridge-client",
    "redirect_uris": ["https://layla.amazon.com/api/skill/link/V", "https://pitangui.amazon.com/api/skill/link/V"],
    "client_auth": "basic"
  },
  "server": {
    "client_id": "app-alexa",
    "paths": {
      "connect": "/connect/client/{client_id}",
      "client_info": "/api/auth/oauth-clients/{client_id}",
      "exchange": "/api/auth/assertion-exchange",
      "whoami": "/api/auth/whoami",
      "version": "/api/system/version"
    },
    "api_key_header": "X-Api-Key",
    "ports": [443],
    "hosts": {"allow": [], "deny": ["blocked.example.org"]},
    "max_origin_length": 200
  },
  "locales": {"supported": ["de-DE", "en-US", "en-GB"], "fallback": "en-US"},
  "default_time_zone": "Europe/Berlin",
  "timeouts": {"server_call_ms": 3000, "request_budget_ms": 6000, "refresh_budget_ms": 2500, "token_deadline_ms": 4000, "link_budget_ms": 8000}
}`

func TestParseProfile(t *testing.T) {
	p, err := ParseProfile([]byte(testProfileJSON))
	if err != nil {
		t.Fatal(err)
	}
	if p.ServerPath(PathConnect) != "/connect/client/app-alexa" || p.ServerPath(PathClientInfo) != "/api/auth/oauth-clients/app-alexa" {
		t.Errorf("paths %q %q", p.ServerPath(PathConnect), p.ServerPath(PathClientInfo))
	}
	if i, ok := p.RedirectIndex("https://pitangui.amazon.com/api/skill/link/V"); !ok || i != 1 {
		t.Error("RedirectIndex")
	}
	if _, ok := p.RedirectIndex("https://pitangui.amazon.com/api/skill/link/V/"); ok {
		t.Error("RedirectIndex must match exactly")
	}
	if u, ok := p.RedirectURI(0); !ok || u != "https://layla.amazon.com/api/skill/link/V" {
		t.Error("RedirectURI")
	}
	if _, ok := p.RedirectURI(2); ok {
		t.Error("RedirectURI out of range")
	}
	if !p.ClientIDMatches("bridge-client") || p.ClientIDMatches("bridge-clien") || p.ClientIDMatches("") {
		t.Error("ClientIDMatches")
	}
	if p.Instance() != (Instance{AppID: "testapp", SkillID: "amzn1.ask.skill.test"}) {
		t.Error("Instance")
	}
	if p.CallbackURL() != "https://voice.example.org/oauth/callback" || p.AuthorizeURL() != "https://voice.example.org/oauth/authorize" {
		t.Error("URLs")
	}
	if reasonOf(p.AddressPolicy().Check(mustOrigin(t, "https://x.blocked.example.org"))) != AddressDenied {
		t.Error("AddressPolicy deny list")
	}
	if Duration(1500).Milliseconds() != 1500 {
		t.Error("Duration")
	}
}

// mutate parses the test profile, applies f to its generic form and returns the JSON.
func mutate(t *testing.T, f func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(testProfileJSON), &m); err != nil {
		t.Fatal(err)
	}
	f(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseProfileRefuses(t *testing.T) {
	sub := func(m map[string]any, k string) map[string]any { return m[k].(map[string]any) }
	tests := map[string]func(m map[string]any){
		"unknown member":         func(m map[string]any) { m["extra"] = 1 },
		"bad app id":             func(m map[string]any) { m["app_id"] = "a b" },
		"other platform":         func(m map[string]any) { m["platform"] = "other" },
		"empty display name":     func(m map[string]any) { m["display_name"] = "" },
		"markup in display name": func(m map[string]any) { m["display_name"] = "<b>x</b>" },
		"empty skill id":         func(m map[string]any) { m["skill_id"] = "" },
		"link host ip":           func(m map[string]any) { m["link_host"] = "127.0.0.1" },
		"link host local":        func(m map[string]any) { m["link_host"] = "voice.local" },
		"no client id":           func(m map[string]any) { sub(m, "alexa")["client_id"] = "" },
		"no redirect uris":       func(m map[string]any) { sub(m, "alexa")["redirect_uris"] = []string{} },
		"http redirect uri":      func(m map[string]any) { sub(m, "alexa")["redirect_uris"] = []string{"http://x.example.org/cb"} },
		"redirect with query":    func(m map[string]any) { sub(m, "alexa")["redirect_uris"] = []string{"https://x.example.org/cb?a=1"} },
		"redirect with fragment": func(m map[string]any) { sub(m, "alexa")["redirect_uris"] = []string{"https://x.example.org/cb#a"} },
		"duplicate redirect": func(m map[string]any) {
			sub(m, "alexa")["redirect_uris"] = []string{"https://x.example.org/cb", "https://x.example.org/cb"}
		},
		"too many redirects": func(m map[string]any) {
			var l []string
			for i := 0; i < 17; i++ {
				l = append(l, "https://x.example.org/cb/"+strings.Repeat("a", i+1))
			}
			sub(m, "alexa")["redirect_uris"] = l
		},
		"client auth":              func(m map[string]any) { sub(m, "alexa")["client_auth"] = "jwt" },
		"server client id":         func(m map[string]any) { sub(m, "server")["client_id"] = "a/b" },
		"missing path":             func(m map[string]any) { delete(sub(sub(m, "server"), "paths"), "whoami") },
		"extra path":               func(m map[string]any) { sub(sub(m, "server"), "paths")["x"] = "/x" },
		"relative path":            func(m map[string]any) { sub(sub(m, "server"), "paths")["whoami"] = "api/whoami" },
		"dot path":                 func(m map[string]any) { sub(sub(m, "server"), "paths")["whoami"] = "/api/../admin" },
		"query in path":            func(m map[string]any) { sub(sub(m, "server"), "paths")["whoami"] = "/api?x=1" },
		"absolute url path":        func(m map[string]any) { sub(sub(m, "server"), "paths")["whoami"] = "//evil.example.org/x" },
		"header":                   func(m map[string]any) { sub(m, "server")["api_key_header"] = "X Api Key" },
		"no ports":                 func(m map[string]any) { sub(m, "server")["ports"] = []int{} },
		"port zero":                func(m map[string]any) { sub(m, "server")["ports"] = []int{0} },
		"duplicate port":           func(m map[string]any) { sub(m, "server")["ports"] = []int{443, 443} },
		"bad host suffix":          func(m map[string]any) { sub(sub(m, "server"), "hosts")["deny"] = []string{"Bad..x"} },
		"origin cap small":         func(m map[string]any) { sub(m, "server")["max_origin_length"] = 10 },
		"no locales":               func(m map[string]any) { sub(m, "locales")["supported"] = []string{} },
		"bad locale":               func(m map[string]any) { sub(m, "locales")["supported"] = []string{"de_DE"} },
		"fallback unsupported":     func(m map[string]any) { sub(m, "locales")["fallback"] = "fr-FR" },
		"no time zone":             func(m map[string]any) { m["default_time_zone"] = "" },
		"bad time zone":            func(m map[string]any) { m["default_time_zone"] = "../x" },
		"call over budget":         func(m map[string]any) { sub(m, "timeouts")["server_call_ms"] = 7000 },
		"call tiny":                func(m map[string]any) { sub(m, "timeouts")["server_call_ms"] = 1 },
		"budget over 7.5 s":        func(m map[string]any) { sub(m, "timeouts")["request_budget_ms"] = 8000 },
		"refresh over token":       func(m map[string]any) { sub(m, "timeouts")["refresh_budget_ms"] = 4000 },
		"token over 4.5 s":         func(m map[string]any) { sub(m, "timeouts")["token_deadline_ms"] = 5000 },
		"link budget under a call": func(m map[string]any) { sub(m, "timeouts")["link_budget_ms"] = 2000 },
		"link budget over 9 s":     func(m map[string]any) { sub(m, "timeouts")["link_budget_ms"] = 9500 },
		"link budget missing":      func(m map[string]any) { delete(sub(m, "timeouts"), "link_budget_ms") },
	}
	for name, f := range tests {
		if _, err := ParseProfile(mutate(t, f)); !errors.Is(err, ErrProfile) {
			t.Errorf("%s: %v, want ErrProfile", name, err)
		}
	}
	for name, data := range map[string]string{
		"not json": "{", "array": "[]", "trailing": testProfileJSON + "{}", "too large": strings.Repeat(" ", maxProfileBytes+1),
	} {
		if _, err := ParseProfile([]byte(data)); !errors.Is(err, ErrProfile) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidServerPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/": true, "/api/courses": true, "/api/studyprograms/12": true, "/a-b_c.d~e": true,
		"": false, "api": false, "//x": false, "/a//b": false, "/a/": false, "/a/../b": false, "/./a": false,
		"/a?b": false, "/a#b": false, "/a%2e": false, "/a b": false, "/" + strings.Repeat("a", 256): false,
	} {
		if got := ValidServerPath(p); got != want {
			t.Errorf("ValidServerPath(%q) = %v", p, got)
		}
	}
}
