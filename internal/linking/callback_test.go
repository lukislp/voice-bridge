package linking

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// tamper changes one character in the middle of a token.
func tamper(tok string) string {
	b := []byte(tok)
	i := len(b) - 8
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	return string(b)
}

func TestCallbackSuccess(t *testing.T) {
	f := newFixture(t)
	state := f.startLinking(t)
	f.up.reset()
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Kind != Redirect || res.Status != ports.StatusFound {
		t.Fatalf("got %+v", res)
	}
	if !strings.HasPrefix(res.Location, testRedirect0+"?") {
		t.Fatalf("location = %q", res.Location)
	}
	q := parseLocation(t, res.Location).Query()
	if q.Get("state") != testAssistState {
		t.Errorf("state = %q, want the assistant's original", q.Get("state"))
	}
	code, err := f.keys.set.Sealer.OpenCode(q.Get("code"), f.clock.Now())
	if err != nil {
		t.Fatalf("the code does not open: %v", err)
	}
	if code.Link.APIKey != testAPIKey || code.Link.UserID != "42" || code.Link.TimeZone != "Europe/Vienna" ||
		code.Link.Origin.String() != testOrigin || code.CodeChallenge != testChallenge || code.RedirectIndex != 0 {
		t.Errorf("code = %+v", code)
	}
	if !code.ExpiresAt.Equal(f.clock.Now().Add(core.CodeLifetime)) {
		t.Errorf("code expires at %v", code.ExpiresAt)
	}

	// The exchange body is the link.v1 JSON with the recomputed verifier.
	st, err := f.keys.set.Sealer.OpenLinkState(state, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := f.keys.set.Sealer.ServerVerifier(st)
	if err != nil {
		t.Fatal(err)
	}
	var exchange *ports.ServerCall
	var versionCalls int
	for _, c := range f.up.recorded() {
		c := c
		switch c.Path {
		case "/api/auth/assertion-exchange":
			exchange = &c
		case "/api/system/version":
			versionCalls++
		}
	}
	if exchange == nil || versionCalls != 1 {
		t.Fatalf("calls = %+v", f.up.recorded())
	}
	if exchange.Method != ports.MethodPost || exchange.Origin.String() != testOrigin || exchange.APIKey != "" ||
		exchange.MaxResponseBytes != maxExchangeBytes {
		t.Errorf("exchange call = %+v", *exchange)
	}
	var body map[string]string
	if err := json.Unmarshal(exchange.Body, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"clientId": testServerID, "assertion": testAssertion, "codeVerifier": verifier}
	if len(body) != len(want) {
		t.Fatalf("exchange body = %s", exchange.Body)
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("exchange body %s = %q, want %q", k, body[k], v)
		}
	}
}

func TestCallbackStateErrors(t *testing.T) {
	cases := []struct {
		name    string
		query   func(f *fixture, state string) url.Values
		advance time.Duration
		want    Problem
		status  int
	}{
		{"missing state", func(*fixture, string) url.Values { return url.Values{"assertion": {testAssertion}} }, 0, ProblemExpired, 400},
		{"garbage state", func(*fixture, string) url.Values { return callbackQuery("not-a-state") }, 0, ProblemExpired, 400},
		{"tampered state", func(_ *fixture, s string) url.Values { return callbackQuery(tamper(s)) }, 0, ProblemExpired, 400},
		{"expired state", func(_ *fixture, s string) url.Values { return callbackQuery(s) }, core.LinkStateLifetime, ProblemExpired, 400},
		{"code in place of a state", func(f *fixture, _ string) url.Values {
			origin, err := core.ParseOrigin(testOrigin)
			if err != nil {
				panic(err)
			}
			code, err := f.keys.set.Sealer.SealCode(core.Link{APIKey: testAPIKey, Origin: origin, UserID: "1"}, testChallenge, 0, f.clock.Now(), f.rnd)
			if err != nil {
				panic(err)
			}
			return callbackQuery(code)
		}, 0, ProblemExpired, 400},
		{"duplicate state", func(_ *fixture, s string) url.Values {
			q := callbackQuery(s)
			q.Add("state", s)
			return q
		}, 0, ProblemBadRequest, 400},
		{"duplicate assertion", func(_ *fixture, s string) url.Values {
			q := callbackQuery(s)
			q.Add("assertion", "other")
			return q
		}, 0, ProblemBadRequest, 400},
		{"duplicate error", func(_ *fixture, s string) url.Values {
			q := callbackQuery(s)
			q.Add("error", "a")
			q.Add("error", "b")
			return q
		}, 0, ProblemBadRequest, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			state := f.startLinking(t)
			q := tc.query(f, state)
			f.up.reset()
			f.clock.Advance(tc.advance)
			res := f.svc.Callback(context.Background(), q, f.cookie)
			if res.Kind != ShowErrorPage || res.Status != tc.status || res.Page.Problem != tc.want {
				t.Fatalf("got %+v", res)
			}
			if res.Location != "" || res.Page.RetryURL != "" {
				t.Errorf("no redirect or retry for a bad state: %+v", res)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("exchanged %d times", n)
			}
		})
	}
}

func TestCallbackAccessDenied(t *testing.T) {
	for _, errCode := range []string{"access_denied", "anything_else"} {
		t.Run(errCode, func(t *testing.T) {
			f := newFixture(t)
			state := f.startLinking(t)
			f.up.reset()
			q := url.Values{"state": {state}, "error": {errCode}}
			res := f.svc.Callback(context.Background(), q, f.cookie)
			if res.Kind != Redirect || res.Status != ports.StatusFound {
				t.Fatalf("got %+v", res)
			}
			if want := testRedirect0 + "?error=access_denied&state=" + testAssistState; res.Location != want {
				t.Errorf("location = %q, want %q", res.Location, want)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("exchanged %d times", n)
			}
		})
	}
}

func TestCallbackKeysUnavailable(t *testing.T) {
	f := newFixture(t)
	state := f.startLinking(t)
	f.keys.setErr(ports.ErrKeysUnavailable)
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("got %+v", res)
	}
	f.keys.setErr(nil)
	f.keys.set = keySet(t, f.profile, false, true, true)
	res = f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("token-only keys: %+v", res)
	}
}

func TestCallbackExchangeFailures(t *testing.T) {
	retry := "/oauth/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testRedirect0},
		"state":                 {testAssistState},
		"code_challenge":        {testChallenge},
		"code_challenge_method": {"S256"},
	}.Encode()
	cases := []struct {
		name      string
		exchange  route
		assertion string
	}{
		{"network error", failure(ports.ErrServerUnreachable), testAssertion},
		{"address refused", failure(ports.ErrAddressRefused), testAssertion},
		{"unauthorized", status(401, `{}`), testAssertion},
		{"server error", status(500, ``), testAssertion},
		{"not json", ok(`<html>`), testAssertion},
		{"no api key", ok(`{"userId":1}`), testAssertion},
		{"no user id", ok(`{"apiKey":"` + testAPIKey + `"}`), testAssertion},
		{"zero user id", ok(`{"userId":0,"apiKey":"` + testAPIKey + `"}`), testAssertion},
		{"api key with a space", ok(`{"userId":1,"apiKey":"a b"}`), testAssertion},
		{"empty assertion", ok(exchangeBody), ""},
		{"assertion with a space", ok(exchangeBody), "a b"},
		{"assertion too long", ok(exchangeBody), strings.Repeat("a", 4097)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			state := f.startLinking(t)
			f.up.set(routeExchange, tc.exchange)
			res := f.svc.Callback(context.Background(), url.Values{"state": {state}, "assertion": {tc.assertion}}, f.cookie)
			if res.Kind != ShowErrorPage || res.Status != ports.StatusBadGateway || res.Page.Problem != ProblemServerFailed {
				t.Fatalf("got %+v", res)
			}
			if res.Page.RetryURL != retry {
				t.Errorf("retry = %q, want %q", res.Page.RetryURL, retry)
			}
			if res.Location != "" {
				t.Errorf("an error page must not redirect: %q", res.Location)
			}
		})
	}
}

func TestCallbackRetryURLIsAValidAuthorizeRequest(t *testing.T) {
	f := newFixture(t)
	state := f.startLinking(t)
	f.up.set(routeExchange, status(500, ``))
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	u := parseLocation(t, res.Page.RetryURL)
	if u.Path != "/oauth/authorize" {
		t.Fatalf("retry path = %q", u.Path)
	}
	if again := f.svc.Authorize(u.Query()); again.Kind != ShowAddressPage {
		t.Fatalf("the retry URL does not lead to the address page: %+v", again)
	}
}

func TestCallbackRandomnessFails(t *testing.T) {
	f := newFixture(t)
	state := f.startLinking(t)
	f.rnd.setFail(true)
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Kind != ShowErrorPage || res.Page.Problem != ProblemServerFailed || res.Page.RetryURL == "" {
		t.Fatalf("got %+v", res)
	}
}

func TestCallbackTimeZone(t *testing.T) {
	cases := []struct {
		name    string
		version route
		want    string
	}{
		{"from the version document", ok(versionBody), "Europe/Vienna"},
		{"unreachable", failure(ports.ErrServerUnreachable), ""},
		{"server error", status(500, ``), ""},
		{"not json", ok(`<html>`), ""},
		{"no version member", ok(`{"timeZone":"Europe/Vienna"}`), ""},
		{"no time zone", ok(`{"version":"1"}`), ""},
		{"time zone of the wrong type", ok(`{"version":"1","timeZone":5}`), ""},
		{"time zone with a bad syntax", ok(`{"version":"1","timeZone":"../etc"}`), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			state := f.startLinking(t)
			f.up.set(routeVersion, tc.version)
			res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
			if res.Kind != Redirect || res.Status != ports.StatusFound {
				t.Fatalf("a version failure must not fail the linking: %+v", res)
			}
			code, err := f.keys.set.Sealer.OpenCode(parseLocation(t, res.Location).Query().Get("code"), f.clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			if code.Link.TimeZone != tc.want {
				t.Errorf("time zone = %q, want %q", code.Link.TimeZone, tc.want)
			}
		})
	}
}

func TestCallbackOriginDeniedSinceLinking(t *testing.T) {
	f := newFixture(t)
	state := f.startLinking(t)
	denied := profileWith(t, func(m map[string]any) {
		m["server"].(map[string]any)["hosts"] = map[string]any{"allow": []string{}, "deny": []string{"myserver.org"}}
	})
	svc, err := New(Config{Profile: denied, Keys: f.keys, Upstream: f.up, Clock: f.clock, Random: f.rnd})
	if err != nil {
		t.Fatal(err)
	}
	f.up.reset()
	res := svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Page.Problem != ProblemExpired || res.Status != ports.StatusBadRequest {
		t.Fatalf("got %+v", res)
	}
	if n := len(f.up.recorded()); n != 0 {
		t.Errorf("called a denied server %d times", n)
	}
}

func TestCallbackRedirectIndexOutsideProfile(t *testing.T) {
	// A state sealed for the second redirect URI, opened by a profile that has only one.
	f := newFixture(t)
	form := submitForm(testAddress)
	form.Set("redirect_uri", testRedirect1)
	state := parseLocation(t, f.svc.Submit(context.Background(), form, ownSource).Location).Query().Get("state")
	one := profileWith(t, func(m map[string]any) {
		m["alexa"].(map[string]any)["redirect_uris"] = []string{testRedirect0}
	})
	svc, err := New(Config{Profile: one, Keys: f.keys, Upstream: f.up, Clock: f.clock, Random: f.rnd})
	if err != nil {
		t.Fatal(err)
	}
	res := svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Page.Problem != ProblemExpired || res.Kind != ShowErrorPage {
		t.Fatalf("got %+v", res)
	}
}
