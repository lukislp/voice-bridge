package linking

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestNewRejectsIncompleteConfig(t *testing.T) {
	f := newFixture(t)
	full := Config{Profile: f.profile, Keys: f.keys, Upstream: f.up, Clock: f.clock, Random: f.rnd}
	cases := map[string]func(c *Config){
		"profile":  func(c *Config) { c.Profile = nil },
		"keys":     func(c *Config) { c.Keys = nil },
		"upstream": func(c *Config) { c.Upstream = nil },
		"clock":    func(c *Config) { c.Clock = nil },
		"random":   func(c *Config) { c.Random = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := full
			mutate(&c)
			if _, err := New(c); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	if _, err := New(full); err != nil {
		t.Fatalf("complete config: %v", err)
	}
}

func TestAuthorize(t *testing.T) {
	long := strings.Repeat("s", maxAssistantState+1)
	cases := []struct {
		name         string
		mutate       func(q url.Values)
		wantKind     ResultKind
		wantStatus   int
		wantProblem  Problem
		wantLocation string // exact, for redirects
	}{
		{"valid", func(url.Values) {}, ShowAddressPage, 200, ProblemNone, ""},
		{"duplicate state", func(q url.Values) { q.Add("state", "other") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"duplicate redirect_uri", func(q url.Values) { q.Add("redirect_uri", testRedirect1) }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"duplicate address", func(q url.Values) { q.Add("address", "a.b.org"); q.Add("address", "c.d.org") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"wrong client id", func(q url.Values) { q.Set("client_id", "someone-else") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"missing client id", func(q url.Values) { q.Del("client_id") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"unknown redirect", func(q url.Values) { q.Set("redirect_uri", "https://evil.example.org/cb") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"redirect with query is not exact", func(q url.Values) { q.Set("redirect_uri", testRedirect0+"?x=1") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"wrong client id beats bad response type", func(q url.Values) { q.Set("client_id", "x"); q.Set("response_type", "token") }, ShowErrorPage, 400, ProblemBadRequest, ""},
		{"second redirect uri", func(q url.Values) { q.Set("redirect_uri", testRedirect1) }, ShowAddressPage, 200, ProblemNone, ""},
		{"response type token", func(q url.Values) { q.Set("response_type", "token") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=unsupported_response_type&state=" + testAssistState},
		{"response type beats missing state", func(q url.Values) { q.Set("response_type", "token"); q.Del("state") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=unsupported_response_type"},
		{"missing state", func(q url.Values) { q.Del("state") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request"},
		// Alexa's real state: about 1,100 characters of base64 with padding.
		{"state of Alexa's length", func(q url.Values) { q.Set("state", strings.Repeat("Ama0", 274)+"=") }, ShowAddressPage, 200, ProblemNone, ""},
		{"state at the limit", func(q url.Values) { q.Set("state", strings.Repeat("s", maxAssistantState)) }, ShowAddressPage, 200, ProblemNone, ""},
		// A literal "+" in the assistant's query decodes to a space; it is echoed back unchanged.
		{"state with a space", func(q url.Values) { q.Set("state", "a b") }, ShowAddressPage, 200, ProblemNone, ""},
		{"challenge with padding", func(q url.Values) { q.Set("code_challenge", testChallenge+"=") }, ShowAddressPage, 200, ProblemNone, ""},
		{"challenge in the standard alphabet", func(q url.Values) {
			q.Set("code_challenge", strings.NewReplacer("-", "+", "_", "/").Replace(testChallenge))
		}, ShowAddressPage, 200, ProblemNone, ""},
		{"challenge with two padding characters", func(q url.Values) { q.Set("code_challenge", testChallenge+"==") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"state with a control character", func(q url.Values) { q.Set("state", "a\x01b") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request"},
		{"state with non ASCII", func(q url.Values) { q.Set("state", "grün") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request"},
		{"state too long", func(q url.Values) { q.Set("state", long) }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request"},
		{"method plain", func(q url.Values) { q.Set("code_challenge_method", "plain") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"method missing", func(q url.Values) { q.Del("code_challenge_method") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"challenge missing", func(q url.Values) { q.Del("code_challenge") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"challenge too short", func(q url.Values) { q.Set("code_challenge", "abc") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"challenge not base64url", func(q url.Values) { q.Set("code_challenge", strings.Repeat("!", 43)) }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=" + testAssistState},
		{"state echo is encoded", func(q url.Values) { q.Set("state", "a&b=c"); q.Set("code_challenge_method", "plain") }, Redirect, 302, ProblemNone,
			testRedirect0 + "?error=invalid_request&state=a%26b%3Dc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			q := authQuery()
			tc.mutate(q)
			res := f.svc.Authorize(q)
			if res.Kind != tc.wantKind || res.Status != tc.wantStatus {
				t.Fatalf("kind/status = %v/%d, want %v/%d (%+v)", res.Kind, res.Status, tc.wantKind, tc.wantStatus, res)
			}
			if res.Page.Problem != tc.wantProblem {
				t.Errorf("problem = %q, want %q", res.Page.Problem, tc.wantProblem)
			}
			switch tc.wantKind {
			case Redirect:
				if res.Location != tc.wantLocation {
					t.Errorf("location = %q, want %q", res.Location, tc.wantLocation)
				}
			case ShowAddressPage:
				if res.Page.DisplayName != "Example App" || res.Page.Params.State != q.Get("state") ||
					res.Page.Params.RedirectURI != q.Get("redirect_uri") || res.Page.Params.CodeChallenge != testChallenge ||
					res.Page.Params.CodeChallengeMethod != "S256" || res.Page.Params.ResponseType != "code" {
					t.Errorf("params = %+v", res.Page)
				}
			case ShowErrorPage:
				if res.Location != "" {
					t.Errorf("an error page must never redirect, got %q", res.Location)
				}
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("authorize called the user's server %d times", n)
			}
		})
	}
}

func TestSubmitRefusedAddresses(t *testing.T) {
	cases := []struct {
		name    string
		address string
		want    core.AddressReason
	}{
		{"empty", "  ", core.AddressEmpty},
		{"plain http", "http://study.myserver.org", core.AddressNotHTTPS},
		{"ip literal", "https://192.0.2.10", core.AddressIPLiteral},
		{"ip literal v6", "https://[2001:db8::1]", core.AddressIPLiteral},
		{"local name", "foo.local", core.AddressReservedName},
		{"localhost", "localhost", core.AddressHostSyntax},
		{"internal name", "nas.internal", core.AddressReservedName},
		{"path", "https://study.myserver.org/app", core.AddressHasPath},
		{"port 8443", "study.myserver.org:8443", core.AddressPort},
		{"user info", "https://me@study.myserver.org", core.AddressUserInfo},
		{"unicode", "stüdy.myserver.org", core.AddressUnicode},
		{"no dot", "myserver", core.AddressHostSyntax},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			res := f.svc.Submit(context.Background(), submitForm(tc.address), ownSource)
			if res.Kind != ShowAddressPage || res.Status != ports.StatusBadRequest {
				t.Fatalf("got %+v", res)
			}
			if res.Page.Problem != ProblemAddress || res.Page.AddressReason != tc.want {
				t.Errorf("problem/reason = %q/%q, want address/%q", res.Page.Problem, res.Page.AddressReason, tc.want)
			}
			if res.Page.Address != tc.address {
				t.Errorf("the typed address must stay in the field, got %q", res.Page.Address)
			}
			if res.Page.Params.State != testAssistState {
				t.Errorf("hidden params lost: %+v", res.Page.Params)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("a refused address was probed %d times", n)
			}
		})
	}
}

func TestSubmitDeniedByProfile(t *testing.T) {
	p := profileWith(t, func(m map[string]any) {
		m["server"].(map[string]any)["hosts"] = map[string]any{"allow": []string{}, "deny": []string{"myserver.org"}}
	})
	f := newFixtureWith(t, p)
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if res.Page.Problem != ProblemAddress || res.Page.AddressReason != core.AddressDenied {
		t.Fatalf("got %+v", res)
	}
}

func TestSubmitParameterErrorsComeFirst(t *testing.T) {
	f := newFixture(t)
	form := submitForm(testAddress)
	form.Set("client_id", "someone-else")
	if res := f.svc.Submit(context.Background(), form, ownSource); res.Kind != ShowErrorPage || res.Status != 400 {
		t.Fatalf("got %+v", res)
	}
	form = submitForm(testAddress)
	form.Set("code_challenge_method", "plain")
	if res := f.svc.Submit(context.Background(), form, ownSource); res.Kind != Redirect || !strings.HasPrefix(res.Location, testRedirect0+"?error=invalid_request") {
		t.Fatalf("got %+v", res)
	}
	form = submitForm(testAddress)
	form.Add("address", "other.myserver.org")
	if res := f.svc.Submit(context.Background(), form, ownSource); res.Kind != ShowErrorPage {
		t.Fatalf("a repeated address must be refused: %+v", res)
	}
	if n := len(f.up.recorded()); n != 0 {
		t.Errorf("probed %d times", n)
	}
}

func TestSubmitKeysUnavailable(t *testing.T) {
	f := newFixture(t)
	f.keys.setErr(ports.ErrKeysUnavailable)
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if res.Kind != ShowErrorPage || res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("got %+v", res)
	}
	if n := len(f.up.recorded()); n != 0 {
		t.Errorf("probed %d times without keys", n)
	}
	// A token-only key set cannot link either.
	f = newFixture(t)
	f.keys.set = keySet(t, f.profile, false, true, true)
	res = f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("got %+v", res)
	}
}

func TestSubmitRandomnessFails(t *testing.T) {
	f := newFixture(t)
	f.rnd.setFail(true)
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("got %+v", res)
	}
}

func TestSubmitProbeOutcomes(t *testing.T) {
	cases := []struct {
		name       string
		routes     map[string]route
		wantProb   Problem
		wantReason core.AddressReason
	}{
		{"version unreachable", map[string]route{routeVersion: failure(ports.ErrServerUnreachable)}, ProblemUnreachable, ""},
		{"version address refused", map[string]route{routeVersion: failure(ports.ErrAddressRefused)}, ProblemAddress, core.AddressNotPublic},
		{"version not found", map[string]route{routeVersion: status(404, `{"version":"1"}`)}, ProblemNotAServer, ""},
		{"version html", map[string]route{routeVersion: ok(`<html>hi</html>`)}, ProblemNotAServer, ""},
		{"version without version member", map[string]route{routeVersion: ok(`{"name":"x"}`)}, ProblemNotAServer, ""},
		{"version empty", map[string]route{routeVersion: ok(`{"version":""}`)}, ProblemNotAServer, ""},
		{"client info not found", map[string]route{routeClientInfo: status(404, ``)}, ProblemDisabled, ""},
		{"client info forbidden", map[string]route{routeClientInfo: status(403, ``)}, ProblemDisabled, ""},
		{"client info unauthorized", map[string]route{routeClientInfo: status(401, ``)}, ProblemDisabled, ""},
		{"client info server error", map[string]route{routeClientInfo: status(500, ``)}, ProblemNotAServer, ""},
		{"client info teapot", map[string]route{routeClientInfo: status(418, ``)}, ProblemNotAServer, ""},
		{"client info unreachable", map[string]route{routeClientInfo: failure(ports.ErrServerUnreachable)}, ProblemUnreachable, ""},
		{"client info address refused", map[string]route{routeClientInfo: failure(ports.ErrAddressRefused)}, ProblemAddress, core.AddressNotPublic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for k, r := range tc.routes {
				f.up.set(k, r)
			}
			res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
			if res.Kind != ShowAddressPage || res.Status != ports.StatusBadGateway {
				t.Fatalf("got %+v", res)
			}
			if res.Page.Problem != tc.wantProb || res.Page.AddressReason != tc.wantReason {
				t.Errorf("problem/reason = %q/%q, want %q/%q", res.Page.Problem, res.Page.AddressReason, tc.wantProb, tc.wantReason)
			}
			if res.Location != "" {
				t.Errorf("failed probe must not redirect: %q", res.Location)
			}
			if res.Page.Address != testOrigin {
				t.Errorf("the page shows the normalised address, got %q", res.Page.Address)
			}
		})
	}
}

func TestSubmitSuccess(t *testing.T) {
	f := newFixture(t)
	res := f.svc.Submit(context.Background(), submitForm("  Study.MyServer.org. "), ownSource)
	if res.Kind != Redirect || res.Status != ports.StatusSeeOther {
		t.Fatalf("got %+v", res)
	}
	if !strings.HasPrefix(res.Location, testOrigin+"/connect/client/"+testServerID+"?") {
		t.Fatalf("location = %q", res.Location)
	}
	q := parseLocation(t, res.Location).Query()
	if got := q.Get("redirect_uri"); got != "https://voice.example.org/oauth/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	if q.Get("code_challenge_method") != "S256" {
		t.Errorf("method = %q", q.Get("code_challenge_method"))
	}
	st, err := f.keys.set.Sealer.OpenLinkState(q.Get("state"), f.clock.Now())
	if err != nil {
		t.Fatalf("the state does not open as a link state: %v", err)
	}
	if st.AssistantState != testAssistState || st.RedirectIndex != 0 || st.CodeChallenge != testChallenge || st.Origin.String() != testOrigin {
		t.Errorf("state = %+v", st)
	}
	verifier, err := f.keys.set.Sealer.ServerVerifier(st)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Get("code_challenge"); got != core.S256(verifier) {
		t.Errorf("code_challenge = %q, want S256 of the derived verifier", got)
	}
	if strings.Contains(res.Location, verifier) || strings.Contains(res.Location, testVerifier) {
		t.Error("a verifier leaked into the redirect")
	}
	calls := f.up.recorded()
	if len(calls) != 2 || calls[0].Path != "/api/system/version" || calls[1].Path != "/api/auth/oauth-clients/"+testServerID {
		t.Fatalf("probe calls = %+v", calls)
	}
	for _, c := range calls {
		if c.Method != ports.MethodGet || c.Origin.String() != testOrigin || c.APIKey != "" ||
			c.MaxResponseBytes != maxProbeBytes || c.Timeout != 3*time.Second {
			t.Errorf("probe call = %+v", c)
		}
	}
}

func TestSubmitSecondRedirectURIIsRemembered(t *testing.T) {
	f := newFixture(t)
	form := submitForm(testAddress)
	form.Set("redirect_uri", testRedirect1)
	res := f.svc.Submit(context.Background(), form, ownSource)
	st, err := f.keys.set.Sealer.OpenLinkState(parseLocation(t, res.Location).Query().Get("state"), f.clock.Now())
	if err != nil || st.RedirectIndex != 1 {
		t.Fatalf("state = %+v, err = %v", st, err)
	}
}

func TestUnreachableMapping(t *testing.T) {
	if p, r := unreachable(errors.New("boom")); p != ProblemUnreachable || r != "" {
		t.Errorf("got %q/%q", p, r)
	}
	if p, r := unreachable(ports.ErrAddressRefused); p != ProblemAddress || r != core.AddressNotPublic {
		t.Errorf("got %q/%q", p, r)
	}
}
