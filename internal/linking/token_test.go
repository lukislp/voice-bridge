package linking

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

func wantError(t *testing.T, res TokenResult, status int, code string) {
	t.Helper()
	if res.Status != status || res.Body.Error != code {
		t.Fatalf("got %d %+v, want %d %s", res.Status, res.Body, status, code)
	}
	if res.Body.AccessToken != "" || res.Body.RefreshToken != "" {
		t.Errorf("an error must not carry tokens: %+v", res.Body)
	}
}

func TestTokenClientAuthentication(t *testing.T) {
	cases := []struct {
		name      string
		req       func(code string) TokenRequest
		status    int
		errCode   string
		challenge bool
	}{
		{"no basic", func(c string) TokenRequest { return TokenRequest{Form: codeForm(c)} }, 401, "invalid_client", true},
		{"wrong secret", func(c string) TokenRequest {
			r := basicRequest(codeForm(c))
			r.BasicSecret = "wrong-secret-wrong-secret"
			return r
		}, 401, "invalid_client", true},
		{"empty secret", func(c string) TokenRequest {
			r := basicRequest(codeForm(c))
			r.BasicSecret = ""
			return r
		}, 401, "invalid_client", true},
		{"wrong id", func(c string) TokenRequest {
			r := basicRequest(codeForm(c))
			r.BasicUser = "someone-else"
			return r
		}, 401, "invalid_client", true},
		{"form secret with basic profile", func(c string) TokenRequest {
			f := codeForm(c)
			f.Set("client_secret", testSecret)
			return basicRequest(f)
		}, 401, "invalid_client", true},
		{"form secret without basic", func(c string) TokenRequest {
			f := codeForm(c)
			f.Set("client_id", testClientID)
			f.Set("client_secret", testSecret)
			return TokenRequest{Form: f}
		}, 401, "invalid_client", true},
		{"form id differs from basic user", func(c string) TokenRequest {
			f := codeForm(c)
			f.Set("client_id", "someone-else")
			return basicRequest(f)
		}, 400, "invalid_request", false},
		{"duplicate parameter", func(c string) TokenRequest {
			f := codeForm(c)
			f.Add("code_verifier", "second")
			return basicRequest(f)
		}, 400, "invalid_request", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			code := f.issueCode(t)
			res := f.svc.Token(context.Background(), tc.req(code))
			wantError(t, res, tc.status, tc.errCode)
			if res.BasicChallenge != tc.challenge {
				t.Errorf("BasicChallenge = %v, want %v", res.BasicChallenge, tc.challenge)
			}
		})
	}
}

func TestTokenClientAuthenticationFormProfile(t *testing.T) {
	p := profileWith(t, func(m map[string]any) { m["alexa"].(map[string]any)["client_auth"] = "body" })
	f := newFixtureWith(t, p)
	code := f.issueCode(t)

	withBasic := f.svc.Token(context.Background(), basicRequest(codeForm(code)))
	wantError(t, withBasic, 400, "invalid_request")

	form := codeForm(code)
	form.Set("client_id", testClientID)
	form.Set("client_secret", "wrong-secret-wrong-secret")
	res := f.svc.Token(context.Background(), TokenRequest{Form: form})
	wantError(t, res, 401, "invalid_client")
	if res.BasicChallenge {
		t.Error("a body profile must not ask for Basic")
	}

	form.Set("client_id", "someone-else")
	form.Set("client_secret", testSecret)
	wantError(t, f.svc.Token(context.Background(), TokenRequest{Form: form}), 401, "invalid_client")

	form.Set("client_id", testClientID)
	if res := f.svc.Token(context.Background(), TokenRequest{Form: form}); res.Status != 200 {
		t.Fatalf("form credentials: %+v", res)
	}
}

func TestTokenAuthorizationCodeSuccess(t *testing.T) {
	f := newFixture(t)
	f.up.reset()
	code := f.issueCode(t)
	f.up.reset()
	res := f.svc.Token(context.Background(), basicRequest(codeForm(code)))
	if res.Status != 200 || res.BasicChallenge {
		t.Fatalf("got %+v", res)
	}
	b := res.Body
	if b.TokenType != "bearer" || b.ExpiresIn != 3600 || b.Error != "" {
		t.Errorf("body = %+v", b)
	}
	sealer := f.keys.set.Sealer
	access, err := sealer.OpenGrant(core.TypeAccess, b.AccessToken, f.clock.Now())
	if err != nil {
		t.Fatalf("the access token does not open: %v", err)
	}
	refresh, err := sealer.OpenGrant(core.TypeRefresh, b.RefreshToken, f.clock.Now())
	if err != nil {
		t.Fatalf("the refresh token does not open: %v", err)
	}
	for _, g := range []core.Grant{access, refresh} {
		if g.Link.APIKey != testAPIKey || g.Link.UserID != "42" || g.Link.TimeZone != "Europe/Vienna" || g.Link.Origin.String() != testOrigin {
			t.Errorf("grant = %+v", g)
		}
	}
	if !access.ExpiresAt.Equal(f.clock.Now().Add(core.AccessLifetime)) || !refresh.ExpiresAt.Equal(f.clock.Now().Add(core.RefreshLifetime)) {
		t.Errorf("lifetimes: access until %v, refresh until %v", access.ExpiresAt, refresh.ExpiresAt)
	}
	if n := len(f.up.recorded()); n != 0 {
		t.Errorf("redeeming a code made %d network calls", n)
	}
	if b.AccessToken == b.RefreshToken {
		t.Error("access and refresh token must differ")
	}
}

func TestTokenAuthorizationCodeFailures(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(f *fixture, form url.Values)
		advance time.Duration
		status  int
		errCode string
	}{
		{"wrong redirect uri", func(_ *fixture, f url.Values) { f.Set("redirect_uri", testRedirect1) }, 0, 400, "invalid_grant"},
		{"unknown redirect uri", func(_ *fixture, f url.Values) { f.Set("redirect_uri", "https://evil.example.org/cb") }, 0, 400, "invalid_grant"},
		{"pkce mismatch", func(_ *fixture, f url.Values) { f.Set("code_verifier", strings.Repeat("z", 50)) }, 0, 400, "invalid_grant"},
		{"verifier too short", func(_ *fixture, f url.Values) { f.Set("code_verifier", "short") }, 0, 400, "invalid_grant"},
		{"expired code", func(*fixture, url.Values) {}, core.CodeLifetime, 400, "invalid_grant"},
		{"tampered code", func(_ *fixture, f url.Values) { f.Set("code", tamper(f.Get("code"))) }, 0, 400, "invalid_grant"},
		{"garbage code", func(_ *fixture, f url.Values) { f.Set("code", "nope") }, 0, 400, "invalid_grant"},
		{"missing code", func(_ *fixture, f url.Values) { f.Del("code") }, 0, 400, "invalid_request"},
		{"missing redirect uri", func(_ *fixture, f url.Values) { f.Del("redirect_uri") }, 0, 400, "invalid_request"},
		{"missing verifier", func(_ *fixture, f url.Values) { f.Del("code_verifier") }, 0, 400, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			form := codeForm(f.issueCode(t))
			tc.mutate(f, form)
			f.clock.Advance(tc.advance)
			wantError(t, f.svc.Token(context.Background(), basicRequest(form)), tc.status, tc.errCode)
		})
	}
}

func TestTokenAuthorizationCodeOneMinuteBeforeExpiryStillWorks(t *testing.T) {
	f := newFixture(t)
	form := codeForm(f.issueCode(t))
	f.clock.Advance(core.CodeLifetime - time.Second)
	if res := f.svc.Token(context.Background(), basicRequest(form)); res.Status != 200 {
		t.Fatalf("got %+v", res)
	}
}

func TestTokenRefreshTokenAsCodeIsInvalidGrant(t *testing.T) {
	f := newFixture(t)
	b := f.issueTokens(t)
	wantError(t, f.svc.Token(context.Background(), basicRequest(codeForm(b.RefreshToken))), 400, "invalid_grant")
	wantError(t, f.svc.Token(context.Background(), basicRequest(codeForm(b.AccessToken))), 400, "invalid_grant")
}

func TestTokenCodeNeedsLinkRing(t *testing.T) {
	// A token-only key set can grant but cannot open a code: the bridge's own failure, 5xx.
	f := newFixture(t)
	code := f.issueCode(t)
	f.keys.set = keySet(t, f.profile, false, true, true)
	wantError(t, f.svc.Token(context.Background(), basicRequest(codeForm(code))), 500, "server_error")
}

func TestTokenKeysUnavailable(t *testing.T) {
	f := newFixture(t)
	code := f.issueCode(t)
	cases := map[string]func(){
		"keys error":      func() { f.keys.setErr(ports.ErrKeysUnavailable) },
		"no token ring":   func() { f.keys.set = keySet(t, f.profile, true, false, true) },
		"no client secrs": func() { f.keys.set = keySet(t, f.profile, true, true, false) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			setup()
			defer func() {
				f.keys.setErr(nil)
				f.keys.set = keySet(t, f.profile, true, true, true)
			}()
			res := f.svc.Token(context.Background(), basicRequest(codeForm(code)))
			wantError(t, res, 503, "temporarily_unavailable")
			if res.Body.Error == "invalid_grant" {
				t.Fatal("unavailable keys must never end a link")
			}
			res = f.svc.Token(context.Background(), basicRequest(refreshForm("whatever")))
			wantError(t, res, 503, "temporarily_unavailable")
		})
	}
}

func TestTokenGrantTypes(t *testing.T) {
	f := newFixture(t)
	wantError(t, f.svc.Token(context.Background(), basicRequest(url.Values{})), 400, "invalid_request")
	wantError(t, f.svc.Token(context.Background(), basicRequest(url.Values{"grant_type": {"password"}})), 400, "unsupported_grant_type")
	wantError(t, f.svc.Token(context.Background(), basicRequest(url.Values{"grant_type": {"client_credentials"}})), 400, "unsupported_grant_type")
	wantError(t, f.svc.Token(context.Background(), basicRequest(url.Values{"grant_type": {"refresh_token"}})), 400, "invalid_request")
}

func TestTokenRefreshWhoAmIOutcomes(t *testing.T) {
	cases := []struct {
		name       string
		whoami     route
		version    route
		wantErr    string // invalid_grant, or "" for new tokens
		wantTZ     string
		wantStatus int
	}{
		{"revoked 401", status(401, ``), ok(versionBody), "invalid_grant", "", 400},
		{"revoked 403", status(403, ``), ok(versionBody), "invalid_grant", "", 400},
		{"ok with a new zone", ok(`{}`), ok(`{"version":"1","timeZone":"Asia/Tokyo"}`), "", "Asia/Tokyo", 200},
		{"ok without a zone keeps the old one", ok(`{}`), ok(`{"version":"1"}`), "", "Europe/Vienna", 200},
		{"ok but version unreachable keeps the old zone", ok(`{}`), failure(ports.ErrServerUnreachable), "", "Europe/Vienna", 200},
		{"server error keeps the link and the zone", status(500, ``), ok(`{"version":"1","timeZone":"Asia/Tokyo"}`), "", "Europe/Vienna", 200},
		{"bad gateway keeps the link", status(502, ``), ok(versionBody), "", "Europe/Vienna", 200},
		{"network error keeps the link and the zone", failure(ports.ErrServerUnreachable), ok(`{"version":"1","timeZone":"Asia/Tokyo"}`), "", "Europe/Vienna", 200},
		{"address refused keeps the link", failure(ports.ErrAddressRefused), failure(ports.ErrAddressRefused), "", "Europe/Vienna", 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			b := f.issueTokens(t)
			f.up.set(routeWhoAmI, tc.whoami)
			f.up.set(routeVersion, tc.version)
			f.up.reset()
			res := f.svc.Token(context.Background(), basicRequest(refreshForm(b.RefreshToken)))
			if tc.wantErr != "" {
				wantError(t, res, tc.wantStatus, tc.wantErr)
				return
			}
			if res.Status != 200 || res.Body.TokenType != "bearer" || res.Body.ExpiresIn != 3600 {
				t.Fatalf("got %+v", res)
			}
			sealer := f.keys.set.Sealer
			access, err := sealer.OpenGrant(core.TypeAccess, res.Body.AccessToken, f.clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			refresh, err := sealer.OpenGrant(core.TypeRefresh, res.Body.RefreshToken, f.clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			if access.Link.TimeZone != tc.wantTZ || refresh.Link.TimeZone != tc.wantTZ {
				t.Errorf("time zone = %q/%q, want %q", access.Link.TimeZone, refresh.Link.TimeZone, tc.wantTZ)
			}
			if access.Link.APIKey != testAPIKey || access.Link.UserID != "42" || access.Link.Origin.String() != testOrigin {
				t.Errorf("link = %+v", access.Link)
			}
			if res.Body.RefreshToken == b.RefreshToken {
				t.Error("the refresh token is sliding: a new one is issued")
			}
		})
	}
}

func TestTokenRefreshCallsTheServerWithTheKey(t *testing.T) {
	f := newFixture(t)
	b := f.issueTokens(t)
	f.up.reset()
	if res := f.svc.Token(context.Background(), basicRequest(refreshForm(b.RefreshToken))); res.Status != 200 {
		t.Fatalf("got %+v", res)
	}
	var whoami *ports.ServerCall
	var versions int
	for _, c := range f.up.recorded() {
		c := c
		switch c.Path {
		case "/api/auth/whoami":
			whoami = &c
		case "/api/system/version":
			versions++
		}
	}
	if whoami == nil || versions != 1 {
		t.Fatalf("calls = %+v", f.up.recorded())
	}
	if whoami.Method != http.MethodGet || whoami.APIKeyHeader != "X-Api-Key" || whoami.APIKey != testAPIKey ||
		whoami.Origin.String() != testOrigin || whoami.Timeout != 2500*time.Millisecond {
		t.Errorf("whoami call = %+v", *whoami)
	}
}

func TestTokenRefreshTokenErrors(t *testing.T) {
	cases := []struct {
		name    string
		tok     func(f *fixture, b TokenBody) string
		advance time.Duration
		status  int
		errCode string
	}{
		{"access token in place of a refresh token", func(_ *fixture, b TokenBody) string { return b.AccessToken }, 0, 400, "invalid_grant"},
		{"tampered", func(_ *fixture, b TokenBody) string { return tamper(b.RefreshToken) }, 0, 400, "invalid_grant"},
		{"garbage", func(*fixture, TokenBody) string { return "garbage" }, 0, 400, "invalid_grant"},
		{"expired", func(_ *fixture, b TokenBody) string { return b.RefreshToken }, core.RefreshLifetime, 400, "invalid_grant"},
		{"missing", func(*fixture, TokenBody) string { return "" }, 0, 400, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			b := f.issueTokens(t)
			tok := tc.tok(f, b)
			f.clock.Advance(tc.advance)
			f.up.reset()
			wantError(t, f.svc.Token(context.Background(), basicRequest(refreshForm(tok))), tc.status, tc.errCode)
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("a bad refresh token caused %d network calls", n)
			}
		})
	}
}

func TestTokenRefreshNeedsTokenRingOnly(t *testing.T) {
	// The refresh path opens a token only: a key set without the link ring must serve it.
	f := newFixture(t)
	b := f.issueTokens(t)
	f.keys.set = keySet(t, f.profile, false, true, true)
	if res := f.svc.Token(context.Background(), basicRequest(refreshForm(b.RefreshToken))); res.Status != 200 {
		t.Fatalf("got %+v", res)
	}
}

func TestTokenOriginDeniedSinceIssue(t *testing.T) {
	f := newFixture(t)
	b := f.issueTokens(t)
	code := f.issueCode(t)
	denied := profileWith(t, func(m map[string]any) {
		m["server"].(map[string]any)["hosts"] = map[string]any{"allow": []string{}, "deny": []string{"myserver.org"}}
	})
	svc, err := New(Config{Profile: denied, Keys: f.keys, Upstream: f.up, Clock: f.clock, Random: f.rnd})
	if err != nil {
		t.Fatal(err)
	}
	f.up.reset()
	wantError(t, svc.Token(context.Background(), basicRequest(refreshForm(b.RefreshToken))), 400, "invalid_grant")
	wantError(t, svc.Token(context.Background(), basicRequest(codeForm(code))), 400, "invalid_grant")
	if n := len(f.up.recorded()); n != 0 {
		t.Errorf("called a denied server %d times", n)
	}
}

func TestTokenIssueRandomnessFails(t *testing.T) {
	f := newFixture(t)
	code := f.issueCode(t)
	f.rnd.setFail(true)
	wantError(t, f.svc.Token(context.Background(), basicRequest(codeForm(code))), 500, "server_error")
}

// TestTokenRefreshStaysWithinTheAssistantsDeadline is the budget test of ADR 0001, section 6,
// step 8: a user's server that never answers must not make the token endpoint miss the
// assistant's 4.5 s deadline, and the link must survive (decision Q4).
func TestTokenRefreshStaysWithinTheAssistantsDeadline(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.issueTokens(t)
	f.up.setBlock(true)

	start := time.Now()
	res := f.svc.Token(context.Background(), basicRequest(refreshForm(b.RefreshToken)))
	elapsed := time.Since(start)

	if elapsed >= 4500*time.Millisecond {
		t.Fatalf("the refresh took %v, the assistant gives up at 4.5 s", elapsed)
	}
	if res.Status != 200 || res.Body.AccessToken == "" || res.Body.RefreshToken == "" {
		t.Fatalf("an unreachable server must not end the link: %+v", res)
	}
	g, err := f.keys.set.Sealer.OpenGrant(core.TypeAccess, res.Body.AccessToken, f.clock.Now())
	if err != nil || g.Link.TimeZone != "Europe/Vienna" || g.Link.APIKey != testAPIKey {
		t.Fatalf("grant = %+v, err = %v", g, err)
	}
}
