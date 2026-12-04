package linking

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// TestLinkHijackIsRefused is the attack of review round 1: the attacker starts linking in
// their own assistant app, types the victim's server and hands the connect URL (with its
// sealed state) to the victim. The victim approves on their own server; the callback then
// arrives in the victim's browser, which never got the attacker's binding cookie.
func TestLinkHijackIsRefused(t *testing.T) {
	f := newFixture(t)
	attackerState := f.startLinking(t)
	attackerCookie := f.cookie

	// The victim has started a linking of their own at some point: another binding cookie.
	f.startLinking(t)
	victimCookie := f.cookie
	if victimCookie == attackerCookie {
		t.Fatal("two linkings share a binding cookie")
	}

	for name, cookie := range map[string]string{
		"no cookie":                        "",
		"another browser's cookie":         victimCookie,
		"a malformed cookie":               "not-a-cookie",
		"the cookie with one char changed": flipLast(attackerCookie),
	} {
		t.Run(name, func(t *testing.T) {
			f.up.reset()
			res := f.svc.Callback(context.Background(), callbackQuery(attackerState), cookie)
			if res.Kind != ShowErrorPage || res.Status != ports.StatusBadRequest || res.Page.Problem != ProblemOtherBrowser {
				t.Fatalf("got %+v, want the other-browser error page", res)
			}
			if res.Location != "" || res.Page.RetryURL != "" || res.ClearBindCookie {
				t.Errorf("no redirect, retry link or cookie change: %+v", res)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("the assertion was exchanged %d times", n)
			}
		})
	}

	// A refusal from the server is not passed to the assistant either without the cookie.
	q := url.Values{"state": {attackerState}, "error": {"access_denied"}}
	if res := f.svc.Callback(context.Background(), q, victimCookie); res.Kind != ShowErrorPage || res.Page.Problem != ProblemOtherBrowser {
		t.Errorf("refusal without the cookie: %+v", res)
	}

	// The attacker's own browser, with its own cookie, completes as usual and the cookie is cleared.
	res := f.svc.Callback(context.Background(), callbackQuery(attackerState), attackerCookie)
	if res.Kind != Redirect || res.Status != ports.StatusFound || !res.ClearBindCookie {
		t.Fatalf("the binding browser: %+v", res)
	}
}

func TestSubmitSetsAFreshBindingCookie(t *testing.T) {
	f := newFixture(t)
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if len(res.SetBindCookie) != 43 || strings.ContainsAny(res.SetBindCookie, "+/=") {
		t.Fatalf("cookie %q", res.SetBindCookie)
	}
	if strings.Contains(res.Location, res.SetBindCookie) {
		t.Error("the cookie value travels in the connect URL")
	}
	// An address page (refused address) sets no cookie.
	bad := f.svc.Submit(context.Background(), submitForm("http://x.example.org"), ownSource)
	if bad.SetBindCookie != "" {
		t.Error("a refused address set a cookie")
	}
}

func flipLast(s string) string {
	if s == "" {
		return "A"
	}
	b := []byte(s)
	if b[len(b)-1] == 'A' {
		b[len(b)-1] = 'B'
	} else {
		b[len(b)-1] = 'A'
	}
	return string(b)
}

func TestValidRedirect(t *testing.T) {
	f := newFixture(t)
	good := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource).Location
	tests := []struct {
		loc  string
		want bool
	}{
		{good, true},
		{testRedirect0 + "?code=abc&state=xyz", true},
		{testRedirect1 + "?error=access_denied", true},
		{testRedirect0, false},                  // no query
		{testRedirect0 + "x?code=1", false},     // a longer path
		{testRedirect0 + "?code=1#frag", false}, // fragment
		{"https://evil.example.org/?" + testRedirect0, false},
		{strings.Replace(good, "/connect/client/", "/other/", 1), false},
		{strings.Replace(good, "https://", "http://", 1), false},
		{strings.Replace(good, "https://", "https://user@", 1), false},
		{"https://127.0.0.1" + "/connect/client/" + testServerID + "?state=x", false},
		{"https://nas.local/connect/client/" + testServerID + "?state=x", false},
		{"https://myserver.org:8443/connect/client/" + testServerID + "?state=x", false},
		{"https://MyServer.org/connect/client/" + testServerID + "?state=x", false}, // not canonical
		{good + "#x", false},
		{"//evil.example.org/connect/client/" + testServerID, false},
		{"/oauth/authorize", false},
		{"javascript:alert(1)", false},
		{"https://myserver.org/connect/client/" + testServerID + "\r\nSet-Cookie: x=y", false},
		{"", false},
		{"https://myserver.org/connect/client/" + testServerID + "?" + strings.Repeat("a", maxRedirectChars), false},
		{"https://myserver.org/connect/client/%2e%2e/x", false},
	}
	for _, tt := range tests {
		if got := f.svc.ValidRedirect(tt.loc); got != tt.want {
			t.Errorf("ValidRedirect(%q) = %v, want %v", tt.loc, got, tt.want)
		}
	}
}
