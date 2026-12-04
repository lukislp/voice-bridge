package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/linking"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// fakeLinking returns canned results and records what it was called with.
type fakeLinking struct {
	authorize linking.Result
	submit    linking.Result
	callback  linking.Result
	token     linking.TokenResult

	gotAuthorize url.Values
	gotSubmit    url.Values
	gotSource    linking.Source
	gotCallback  url.Values
	gotToken     linking.TokenRequest
	gotCookie    string
	calls        int

	// refuseRedirect makes ValidRedirect refuse every target.
	refuseRedirect bool
	gotRedirect    string
}

func (f *fakeLinking) Authorize(q url.Values) linking.Result {
	f.calls++
	f.gotAuthorize = q
	return f.authorize
}

func (f *fakeLinking) Submit(_ context.Context, form url.Values, src linking.Source) linking.Result {
	f.calls++
	f.gotSubmit = form
	f.gotSource = src
	return f.submit
}

func (f *fakeLinking) Callback(_ context.Context, q url.Values, bindCookie string) linking.Result {
	f.calls++
	f.gotCallback = q
	f.gotCookie = bindCookie
	return f.callback
}

func (f *fakeLinking) Token(_ context.Context, req linking.TokenRequest) linking.TokenResult {
	f.calls++
	f.gotToken = req
	return f.token
}

func (f *fakeLinking) ValidRedirect(loc string) bool {
	f.gotRedirect = loc
	return !f.refuseRedirect
}

const formType = "application/x-www-form-urlencoded"

func do(t *testing.T, h http.Handler, method, target, contentType string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertSecureHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		// The edge passes a 502/503/504 page through only with this marker (edge/README.md).
		"X-VB-Origin": "link",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
}

func addressPage() linking.Result {
	return linking.Result{
		Kind:   linking.ShowAddressPage,
		Status: http.StatusOK,
		Page: linking.Page{
			DisplayName: "Example App",
			Params: linking.AuthParams{
				ResponseType: "code", ClientID: "cid", RedirectURI: "https://r.example/cb",
				State: "st", CodeChallenge: "ch", CodeChallengeMethod: "S256",
			},
		},
	}
}

func TestRoutesAndMethods(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		ct          string
		wantStatus  int
		wantAllow   string
		noAllowEver bool
	}{
		{"authorize GET", http.MethodGet, PathAuthorize, "", http.StatusOK, "", false},
		{"authorize POST", http.MethodPost, PathAuthorize, formType, http.StatusOK, "", false},
		{"authorize PUT", http.MethodPut, PathAuthorize, "", http.StatusMethodNotAllowed, "GET, POST", false},
		{"authorize DELETE", http.MethodDelete, PathAuthorize, "", http.StatusMethodNotAllowed, "GET, POST", false},
		{"callback GET", http.MethodGet, PathCallback, "", http.StatusOK, "", false},
		{"callback POST", http.MethodPost, PathCallback, formType, http.StatusMethodNotAllowed, "GET", false},
		{"token POST", http.MethodPost, PathToken, formType, http.StatusOK, "", false},
		{"token GET", http.MethodGet, PathToken, "", http.StatusMethodNotAllowed, "POST", false},
		{"token PUT", http.MethodPut, PathToken, "", http.StatusMethodNotAllowed, "POST", false},
		{"health GET", http.MethodGet, PathHealth, "", http.StatusOK, "", false},
		{"health HEAD", http.MethodHead, PathHealth, "", http.StatusOK, "", false},
		{"health POST", http.MethodPost, PathHealth, "", http.StatusMethodNotAllowed, "", true},
		{"style GET", http.MethodGet, "/static/style.css", "", http.StatusOK, "", false},
		{"style HEAD", http.MethodHead, "/static/style.css", "", http.StatusOK, "", false},
		{"style POST", http.MethodPost, "/static/style.css", "", http.StatusMethodNotAllowed, "", true},
		{"unknown path", http.MethodGet, "/", "", http.StatusNotFound, "", true},
		{"authorize trailing slash", http.MethodGet, PathAuthorize + "/", "", http.StatusNotFound, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinking{
				authorize: addressPage(),
				submit:    addressPage(),
				callback:  addressPage(),
				token:     linking.TokenResult{Status: http.StatusOK, Body: linking.TokenBody{AccessToken: "x"}},
			}
			rec := do(t, New(f), tc.method, tc.path, tc.ct, strings.NewReader("a=b"), nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantAllow != "" && rec.Header().Get("Allow") != tc.wantAllow {
				t.Errorf("Allow = %q, want %q", rec.Header().Get("Allow"), tc.wantAllow)
			}
			assertSecureHeaders(t, rec)
			if tc.wantStatus == http.StatusMethodNotAllowed && f.calls != 0 {
				t.Errorf("the service was called %d times on a refused method", f.calls)
			}
		})
	}
}

func TestSecurityHeadersOnEveryAnswer(t *testing.T) {
	f := &fakeLinking{
		authorize: addressPage(),
		callback:  linking.Result{Kind: linking.Redirect, Status: http.StatusFound, Location: "https://x.example/"},
		token:     linking.TokenResult{Status: http.StatusBadRequest, Body: linking.TokenBody{Error: "invalid_request"}},
	}
	h := New(f)
	tests := []struct {
		name, method, path, ct, body string
	}{
		{"html", http.MethodGet, PathAuthorize, "", ""},
		{"redirect", http.MethodGet, PathCallback, "", ""},
		{"json", http.MethodPost, PathToken, formType, "a=b"},
		{"form refused 415", http.MethodPost, PathToken, "text/plain", "a=b"},
		{"form refused 400", http.MethodPost, PathToken, formType, "%zz"},
		{"health", http.MethodGet, PathHealth, "", ""},
		{"css", http.MethodGet, "/static/style.css", "", ""},
		{"404", http.MethodGet, "/nope", "", ""},
		{"405", http.MethodDelete, PathAuthorize, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, tc.method, tc.path, tc.ct, strings.NewReader(tc.body), nil)
			assertSecureHeaders(t, rec)
		})
	}
}

func TestOriginMarkerOnDeliberateGatewayStatusPages(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		page := addressPage()
		page.Status = status
		f := &fakeLinking{authorize: page, callback: page}
		h := New(f)
		for _, path := range []string{PathAuthorize, PathCallback} {
			rec := do(t, h, http.MethodGet, path, "", nil, nil)
			if rec.Code != status {
				t.Fatalf("%s status = %d, want %d", path, rec.Code, status)
			}
			assertSecureHeaders(t, rec)
		}
	}
}

func TestContentSecurityPolicyOnlyOnHTML(t *testing.T) {
	f := &fakeLinking{
		authorize: addressPage(),
		callback:  linking.Result{Kind: linking.Redirect, Status: http.StatusSeeOther, Location: "https://x.example/"},
		token:     linking.TokenResult{Status: http.StatusOK},
	}
	h := New(f)

	html := do(t, h, http.MethodGet, PathAuthorize, "", nil, nil)
	if got := html.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
		t.Errorf("CSP on HTML = %q", got)
	}
	if ct := html.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("HTML content type = %q", ct)
	}

	others := []struct {
		name, method, path, ct string
	}{
		{"redirect", http.MethodGet, PathCallback, ""},
		{"json", http.MethodPost, PathToken, formType},
		{"health", http.MethodGet, PathHealth, ""},
		{"css", http.MethodGet, "/static/style.css", ""},
		{"404", http.MethodGet, "/nope", ""},
	}
	for _, tc := range others {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, h, tc.method, tc.path, tc.ct, strings.NewReader(""), nil)
			if got := rec.Header().Get("Content-Security-Policy"); got != "" {
				t.Errorf("CSP = %q, want none", got)
			}
		})
	}
}

func TestAuthorizePassesQueryAndFormToService(t *testing.T) {
	f := &fakeLinking{authorize: addressPage(), submit: addressPage(), callback: addressPage()}
	h := New(f)

	do(t, h, http.MethodGet, PathAuthorize+"?client_id=c1&state=s%201", "", nil, nil)
	if f.gotAuthorize.Get("client_id") != "c1" || f.gotAuthorize.Get("state") != "s 1" {
		t.Errorf("Authorize got %v", f.gotAuthorize)
	}

	do(t, h, http.MethodPost, PathAuthorize, formType+"; charset=UTF-8", strings.NewReader("address=a.example&state=s%2B1"), nil)
	if f.gotSubmit.Get("address") != "a.example" || f.gotSubmit.Get("state") != "s+1" {
		t.Errorf("Submit got %v", f.gotSubmit)
	}

	do(t, h, http.MethodGet, PathCallback+"?code=c&state=z", "", nil, nil)
	if f.gotCallback.Get("code") != "c" || f.gotCallback.Get("state") != "z" {
		t.Errorf("Callback got %v", f.gotCallback)
	}
}

// The adapter hands the browser's Origin and Sec-Fetch-Site to the service as they came; the
// same-origin decision is the service's (audit M5).
func TestSubmitPassesOriginHeadersToService(t *testing.T) {
	f := &fakeLinking{submit: addressPage()}
	h := New(f)
	do(t, h, http.MethodPost, PathAuthorize, formType, strings.NewReader("address=a.example"),
		map[string]string{"Origin": "https://voice.example.org", "Sec-Fetch-Site": "same-origin"})
	if f.gotSource != (linking.Source{Origin: "https://voice.example.org", FetchSite: "same-origin"}) {
		t.Errorf("source = %+v", f.gotSource)
	}
	do(t, h, http.MethodPost, PathAuthorize, formType, strings.NewReader("address=a.example"), nil)
	if f.gotSource != (linking.Source{}) {
		t.Errorf("source without headers = %+v", f.gotSource)
	}
}

func TestAddressPageEscapesHiddenFields(t *testing.T) {
	const evil = `"><script>alert(1)</script>`
	res := addressPage()
	res.Page.Address = evil
	res.Page.DisplayName = "<b>App</b>"
	res.Page.Params = linking.AuthParams{
		ResponseType: evil, ClientID: evil, RedirectURI: evil,
		State: evil, CodeChallenge: evil, CodeChallengeMethod: evil,
	}
	res.Page.RetryURL = "javascript:alert(1)"
	rec := do(t, New(&fakeLinking{authorize: res}), http.MethodGet, PathAuthorize, "", nil, nil)
	body := rec.Body.String()

	if strings.Contains(body, "<script>") || strings.Contains(body, "<b>App") {
		t.Fatalf("unescaped markup in page:\n%s", body)
	}
	if strings.Contains(body, `value=""><`) {
		t.Fatalf("attribute breakout in page:\n%s", body)
	}
	if n := strings.Count(body, "&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"); n < 7 {
		t.Errorf("escaped payload found %d times, want at least 7 (address and 6 hidden fields)", n)
	}
	if strings.Contains(body, `href="javascript:`) {
		t.Errorf("javascript: URL kept in the retry link")
	}
}

func TestAddressPageStructure(t *testing.T) {
	res := addressPage()
	res.Page.Address = "my.example"
	rec := do(t, New(&fakeLinking{authorize: res}), http.MethodGet, PathAuthorize, "", nil, nil)
	body := rec.Body.String()
	for _, want := range []string{
		`<html lang="en">`,
		`<title>Example App</title>`,
		`<form method="post" action="/oauth/authorize">`,
		`name="response_type" value="code"`,
		`name="client_id" value="cid"`,
		`name="redirect_uri" value="https://r.example/cb"`,
		`name="state" value="st"`,
		`name="code_challenge" value="ch"`,
		`name="code_challenge_method" value="S256"`,
		`value="my.example"`,
		english.Intro,
		english.Continue,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, `class="problem"`) {
		t.Errorf("a fresh address page shows a problem")
	}
	if strings.Contains(body, "<script") {
		t.Errorf("the page has a script element")
	}
}

func TestErrorPageHasNoForm(t *testing.T) {
	res := linking.Result{
		Kind:   linking.ShowErrorPage,
		Status: http.StatusBadRequest,
		Page: linking.Page{
			DisplayName: "Example App",
			Problem:     linking.ProblemExpired,
			RetryURL:    "https://assistant.example/retry?x=1&y=2",
		},
	}
	rec := do(t, New(&fakeLinking{callback: res}), http.MethodGet, PathCallback, "", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<form") || strings.Contains(body, english.Intro) {
		t.Errorf("error page renders the form:\n%s", body)
	}
	if !strings.Contains(body, template.HTMLEscapeString(english.problems[linking.ProblemExpired])) {
		t.Errorf("error page lacks the problem text")
	}
	if !strings.Contains(body, `href="https://assistant.example/retry?x=1&amp;y=2"`) || !strings.Contains(body, english.Retry) {
		t.Errorf("error page lacks the retry link:\n%s", body)
	}
}

func TestLanguageNegotiation(t *testing.T) {
	tests := []struct {
		accept string
		want   string
	}{
		{"", "en"},
		{"de", "de"},
		{"de-DE,de;q=0.9,en;q=0.8", "de"},
		{"DE-at", "de"},
		{" de ; q=0.5", "de"},
		{"en-US,de;q=0.9", "en"},
		{"fr", "en"},
		{"deu", "en"},
		{"d", "en"},
		{"*", "en"},
	}
	for _, tc := range tests {
		t.Run(tc.accept, func(t *testing.T) {
			if got := language(tc.accept); got != tc.want {
				t.Errorf("language(%q) = %q, want %q", tc.accept, got, tc.want)
			}
		})
	}
}

func TestPageRendersInTheNegotiatedLanguage(t *testing.T) {
	res := addressPage()
	res.Page.Problem = linking.ProblemAddress
	res.Page.AddressReason = "not_https"
	h := New(&fakeLinking{authorize: res})

	de := do(t, h, http.MethodGet, PathAuthorize, "", nil, map[string]string{"Accept-Language": "de-DE,en;q=0.5"}).Body.String()
	en := do(t, h, http.MethodGet, PathAuthorize, "", nil, map[string]string{"Accept-Language": "en-GB"}).Body.String()
	none := do(t, h, http.MethodGet, PathAuthorize, "", nil, nil).Body.String()

	if !strings.Contains(de, `<html lang="de">`) || !strings.Contains(de, german.Intro) || !strings.Contains(de, german.addresses["not_https"]) {
		t.Errorf("German page is not German:\n%s", de)
	}
	if strings.Contains(de, english.Intro) {
		t.Errorf("German page contains English intro")
	}
	for name, page := range map[string]string{"en": en, "none": none} {
		if !strings.Contains(page, `<html lang="en">`) || !strings.Contains(page, english.Intro) || !strings.Contains(page, english.addresses["not_https"]) {
			t.Errorf("%s page is not English:\n%s", name, page)
		}
	}
}

var allProblems = []linking.Problem{
	linking.ProblemBadRequest, linking.ProblemAddress, linking.ProblemUnreachable,
	linking.ProblemNotAServer, linking.ProblemDisabled, linking.ProblemExpired,
	linking.ProblemServerFailed, linking.ProblemUnavailable,
}

func TestEveryProblemHasAMessageInBothLanguages(t *testing.T) {
	for _, lang := range []string{"en", "de"} {
		tx := textsFor(lang)
		for _, p := range allProblems {
			if m := tx.message(linking.Page{Problem: p}); m == "" {
				t.Errorf("%s: problem %q has no message", lang, p)
			}
		}
		if m := tx.message(linking.Page{Problem: linking.ProblemNone}); m != "" {
			t.Errorf("%s: ProblemNone has message %q", lang, m)
		}
	}
	// The two languages say different things.
	for _, p := range allProblems {
		if english.message(linking.Page{Problem: p}) == german.message(linking.Page{Problem: p}) {
			t.Errorf("problem %q has the same text in both languages", p)
		}
	}
}

func TestEveryAddressReasonHasAMessageInBothLanguages(t *testing.T) {
	// Every reason the core can produce has a dedicated text; only an unknown one falls back.
	generic := map[core.AddressReason]bool{}
	reasons := []core.AddressReason{
		core.AddressEmpty, core.AddressNotHTTPS, core.AddressUserInfo, core.AddressHasPath,
		core.AddressPort, core.AddressIPLiteral, core.AddressUnicode, core.AddressHostSyntax,
		core.AddressReservedName, core.AddressDenied, core.AddressNotAllowed, core.AddressTooLong,
		core.AddressNotPublic,
	}
	for _, lang := range []string{"en", "de"} {
		tx := textsFor(lang)
		for _, r := range reasons {
			page := linking.Page{Problem: linking.ProblemAddress, AddressReason: r}
			m := tx.message(page)
			if m == "" {
				t.Errorf("%s: reason %q has no message", lang, r)
			}
			_, dedicated := tx.addresses[page.AddressReason]
			if dedicated == generic[r] {
				t.Errorf("%s: reason %q dedicated=%v, want %v", lang, r, dedicated, !generic[r])
			}
			if !dedicated && m != tx.addressFallback {
				t.Errorf("%s: reason %q does not use the fallback", lang, r)
			}
		}
	}
}

func TestAddressFallback(t *testing.T) {
	for _, lang := range []string{"en", "de"} {
		tx := textsFor(lang)
		if tx.addressFallback == "" {
			t.Fatalf("%s: no address fallback", lang)
		}
		page := linking.Page{Problem: linking.ProblemAddress, AddressReason: "something_new"}
		if got := tx.message(page); got != tx.addressFallback {
			t.Errorf("%s: unknown reason message = %q", lang, got)
		}
		page.AddressReason = ""
		if got := tx.message(page); got != tx.addressFallback {
			t.Errorf("%s: empty reason message = %q", lang, got)
		}
	}
}

func TestRedirects(t *testing.T) {
	tests := []struct {
		name   string
		status int
		loc    string
	}{
		{"found", http.StatusFound, "https://user.example/link?x=1"},
		{"see other", http.StatusSeeOther, "https://assistant.example/cb?code=c&state=s"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := linking.Result{Kind: linking.Redirect, Status: tc.status, Location: tc.loc}
			f := &fakeLinking{authorize: res, submit: res, callback: res}
			h := New(f)
			for _, rec := range []*httptest.ResponseRecorder{
				do(t, h, http.MethodGet, PathAuthorize, "", nil, nil),
				do(t, h, http.MethodPost, PathAuthorize, formType, strings.NewReader("address=x"), nil),
				do(t, h, http.MethodGet, PathCallback, "", nil, nil),
			} {
				if rec.Code != tc.status {
					t.Errorf("status = %d, want %d", rec.Code, tc.status)
				}
				if got := rec.Header().Get("Location"); got != tc.loc {
					t.Errorf("Location = %q, want %q", got, tc.loc)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("redirect has a body: %q", rec.Body.String())
				}
				if rec.Header().Get("Content-Security-Policy") != "" {
					t.Errorf("redirect has a CSP")
				}
			}
		})
	}
}

func TestFormErrors(t *testing.T) {
	tests := []struct {
		name string
		path string
		ct   string
		body io.Reader
		want int
	}{
		{"token no content type", PathToken, "", strings.NewReader("a=b"), http.StatusUnsupportedMediaType},
		{"token json", PathToken, "application/json", strings.NewReader("{}"), http.StatusUnsupportedMediaType},
		{"authorize multipart", PathAuthorize, "multipart/form-data; boundary=x", strings.NewReader("a=b"), http.StatusUnsupportedMediaType},
		{"token oversize", PathToken, formType, strings.NewReader("a=" + strings.Repeat("x", maxFormBytes)), http.StatusRequestEntityTooLarge},
		{"authorize oversize", PathAuthorize, formType, strings.NewReader(strings.Repeat("a", maxFormBytes+1)), http.StatusRequestEntityTooLarge},
		{"token body read error", PathToken, formType, errReader{}, http.StatusRequestEntityTooLarge},
		{"token bad escape", PathToken, formType, strings.NewReader("a=%zz"), http.StatusBadRequest},
		{"authorize bad escape", PathAuthorize, formType, strings.NewReader("address=%"), http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinking{}
			rec := do(t, New(f), http.MethodPost, tc.path, tc.ct, tc.body, nil)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
			if f.calls != 0 {
				t.Errorf("service called %d times for a refused body", f.calls)
			}
		})
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestFormContentTypeIsCaseAndParameterInsensitive(t *testing.T) {
	for _, ct := range []string{
		"application/x-www-form-urlencoded",
		"Application/X-WWW-Form-Urlencoded",
		"application/x-www-form-urlencoded; charset=utf-8",
		" application/x-www-form-urlencoded ;charset=UTF-8",
	} {
		t.Run(ct, func(t *testing.T) {
			f := &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
			rec := do(t, New(f), http.MethodPost, PathToken, ct, strings.NewReader("grant_type=x"), nil)
			if rec.Code != http.StatusOK || f.gotToken.Form.Get("grant_type") != "x" {
				t.Errorf("status = %d, form = %v", rec.Code, f.gotToken.Form)
			}
		})
	}
}

func TestFormBodyExactlyAtLimitIsAccepted(t *testing.T) {
	body := "a=" + strings.Repeat("x", maxFormBytes-2)
	if len(body) != maxFormBytes {
		t.Fatalf("test body is %d bytes", len(body))
	}
	f := &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
	rec := do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader(body), nil)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func basic(user, secret string) map[string]string {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.SetBasicAuth(user, secret)
	return map[string]string{"Authorization": req.Header.Get("Authorization")}
}

func TestTokenBasicCredentialsAreFormDecoded(t *testing.T) {
	tests := []struct {
		name         string
		user, secret string
		wantUser     string
		wantSecret   string
	}{
		{"plain", "client", "secret", "client", "secret"},
		{"encoded colon", "a%3Ab", "s%3Ac", "a:b", "s:c"},
		{"plus is space", "a+b", "x+y", "a b", "x y"},
		{"percent", "100%25", "%2B", "100%", "+"},
		{"empty", "", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
			rec := do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader("grant_type=authorization_code"), basic(tc.user, tc.secret))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			got := f.gotToken
			if !got.Basic || got.BasicUser != tc.wantUser || got.BasicSecret != tc.wantSecret {
				t.Errorf("request = %+v, want user %q secret %q", got, tc.wantUser, tc.wantSecret)
			}
			if got.Form.Get("grant_type") != "authorization_code" {
				t.Errorf("form lost: %v", got.Form)
			}
		})
	}
}

func TestTokenWithoutBasicHeader(t *testing.T) {
	f := &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
	do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader("client_id=c&client_secret=s"), nil)
	if f.gotToken.Basic || f.gotToken.BasicUser != "" || f.gotToken.BasicSecret != "" {
		t.Errorf("Basic set without a header: %+v", f.gotToken)
	}
	if f.gotToken.Form.Get("client_secret") != "s" {
		t.Errorf("form not passed: %v", f.gotToken.Form)
	}
}

func TestTokenBadPercentEncodingInBasicIs400(t *testing.T) {
	tests := []struct{ name, user, secret string }{
		{"user", "a%zz", "ok"},
		{"secret", "ok", "%"},
		{"both", "%g", "%h"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinking{}
			rec := do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader("a=b"), basic(tc.user, tc.secret))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if f.calls != 0 {
				t.Errorf("service called for undecodable credentials")
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("content type = %q", ct)
			}
			var body linking.TokenBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != "invalid_request" {
				t.Errorf("body = %q (%v)", rec.Body.String(), err)
			}
			assertSecureHeaders(t, rec)
		})
	}
}

func TestTokenAnswer(t *testing.T) {
	tests := []struct {
		name          string
		res           linking.TokenResult
		wantChallenge bool
	}{
		{
			"success",
			linking.TokenResult{Status: http.StatusOK, Body: linking.TokenBody{AccessToken: "at", TokenType: "bearer", ExpiresIn: 3600, RefreshToken: "rt"}},
			false,
		},
		{
			"client error with challenge",
			linking.TokenResult{Status: http.StatusUnauthorized, Body: linking.TokenBody{Error: "invalid_client"}, BasicChallenge: true},
			true,
		},
		{
			"grant error",
			linking.TokenResult{Status: http.StatusBadRequest, Body: linking.TokenBody{Error: "invalid_grant"}},
			false,
		},
		{
			"server error",
			linking.TokenResult{Status: http.StatusServiceUnavailable, Body: linking.TokenBody{Error: "temporarily_unavailable"}},
			false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, New(&fakeLinking{token: tc.res}), http.MethodPost, PathToken, formType, strings.NewReader("a=b"), nil)
			if rec.Code != tc.res.Status {
				t.Errorf("status = %d, want %d", rec.Code, tc.res.Status)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("content type = %q", ct)
			}
			if rec.Header().Get("Pragma") != "no-cache" {
				t.Errorf("Pragma = %q", rec.Header().Get("Pragma"))
			}
			assertSecureHeaders(t, rec)
			challenge := rec.Header().Get("WWW-Authenticate")
			if tc.wantChallenge && challenge != `Basic realm="token"` {
				t.Errorf("WWW-Authenticate = %q", challenge)
			}
			if !tc.wantChallenge && challenge != "" {
				t.Errorf("unexpected WWW-Authenticate %q", challenge)
			}
			var got linking.TokenBody
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body is not JSON: %v", err)
			}
			if got != tc.res.Body {
				t.Errorf("body = %+v, want %+v", got, tc.res.Body)
			}
		})
	}
}

func TestStaticFiles(t *testing.T) {
	h := New(&fakeLinking{})

	rec := do(t, h, http.MethodGet, "/static/style.css", "", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("style.css status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/css; charset=utf-8" {
		t.Errorf("style.css content type = %q", ct)
	}
	if rec.Body.Len() == 0 {
		t.Errorf("style.css is empty")
	}

	head := do(t, h, http.MethodHead, "/static/style.css", "", nil, nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("HEAD style.css = %d %q", head.Code, head.Header().Get("Content-Type"))
	}

	for _, p := range []string{
		"/static/", "/static", "/static/x", "/static/style.css/", "/static/../go.mod",
		"/static/style.css.map", "/static/%2e%2e/server.go", "/static/server.go", "/static/style.CSS",
	} {
		t.Run(p, func(t *testing.T) {
			r := do(t, h, http.MethodGet, p, "", nil, nil)
			if r.Code == http.StatusOK {
				t.Fatalf("GET %s answered 200: %q", p, r.Body.String())
			}
			assertSecureHeaders(t, r)
		})
	}
}

func TestHealthz(t *testing.T) {
	rec := do(t, New(&fakeLinking{}), http.MethodGet, PathHealth, "", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Errorf("healthz = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("content type = %q", ct)
	}
	head := do(t, New(&fakeLinking{}), http.MethodHead, PathHealth, "", nil, nil)
	if head.Code != http.StatusOK {
		t.Errorf("HEAD healthz = %d", head.Code)
	}
}

func TestHealthzFollowsReadiness(t *testing.T) {
	notReady := WithReady(func(context.Context) error { return errors.New("keys unavailable") })
	rec := do(t, New(&fakeLinking{}, notReady), http.MethodGet, PathHealth, "", nil, nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "unavailable\n" {
		t.Errorf("not ready: healthz = %d %q", rec.Code, rec.Body.String())
	}
	ready := WithReady(func(context.Context) error { return nil })
	if rec := do(t, New(&fakeLinking{}, ready), http.MethodGet, PathHealth, "", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("ready: healthz = %d", rec.Code)
	}
	// The cause is never named.
	if strings.Contains(rec.Body.String(), "keys") {
		t.Error("the health answer names the cause")
	}
}

func TestWriteJSONMarshalFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, make(chan int))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q", rec.Body.String())
	}
}

func TestStyleSheetServedFromEmbed(t *testing.T) {
	data, err := staticFiles.ReadFile("static/style.css")
	if err != nil {
		t.Fatal(err)
	}
	rec := do(t, New(&fakeLinking{}), http.MethodGet, "/static/style.css", "", nil, nil)
	if rec.Body.String() != string(data) {
		t.Errorf("served style sheet differs from the embedded file")
	}
}

func TestTokenPrefersTheEdgeCredentialHeader(t *testing.T) {
	f := &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
	headers := map[string]string{
		// The edge signs its own request in Authorization and passes the assistant's on.
		"Authorization":           "AWS4-HMAC-SHA256 Credential=x",
		ClientAuthorizationHeader: basic("client", "secret")["Authorization"],
	}
	do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader("grant_type=authorization_code"), headers)
	if !f.gotToken.Basic || f.gotToken.BasicUser != "client" || f.gotToken.BasicSecret != "secret" {
		t.Errorf("request = %+v, want the credentials of %s", f.gotToken, ClientAuthorizationHeader)
	}
	f = &fakeLinking{token: linking.TokenResult{Status: http.StatusOK}}
	do(t, New(f), http.MethodPost, PathToken, formType, strings.NewReader("grant_type=authorization_code"),
		map[string]string{ClientAuthorizationHeader: "Bearer x"})
	if f.gotToken.Basic {
		t.Errorf("a non-Basic edge header was read as credentials: %+v", f.gotToken)
	}
}

func TestBindCookieIsSetWithTheExactAttributes(t *testing.T) {
	f := &fakeLinking{submit: linking.Result{Kind: linking.Redirect, Status: http.StatusSeeOther,
		Location: "https://study.example.org/connect/client/x?state=s", SetBindCookie: "abc"}}
	rec := do(t, New(f), http.MethodPost, PathAuthorize, formType, strings.NewReader("address=x"), nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d", rec.Code)
	}
	got := rec.Header().Values("Set-Cookie")
	want := "__Host-vb_bind=abc; Path=/; Max-Age=600; HttpOnly; Secure; SameSite=Lax"
	if len(got) != 1 || got[0] != want {
		t.Errorf("Set-Cookie = %q, want %q", got, want)
	}
	if strings.Contains(got[0], "Domain") {
		t.Error("a __Host- cookie must not carry a Domain")
	}
}

func TestBindCookieIsReadAndCleared(t *testing.T) {
	f := &fakeLinking{callback: linking.Result{Kind: linking.Redirect, Status: http.StatusFound,
		Location: "https://layla.amazon.com/x?code=c", ClearBindCookie: true}}
	rec := do(t, New(f), http.MethodGet, PathCallback+"?state=s", "", nil,
		map[string]string{"Cookie": "other=1; " + BindCookieName + "=the-value"})
	if f.gotCookie != "the-value" {
		t.Errorf("cookie passed on = %q", f.gotCookie)
	}
	got := rec.Header().Get("Set-Cookie")
	if !strings.HasPrefix(got, BindCookieName+"=;") || !strings.Contains(got, "Max-Age=0") || !strings.Contains(got, "Path=/") ||
		!strings.Contains(got, "Secure") {
		t.Errorf("Set-Cookie = %q, want the cookie deleted", got)
	}
	f = &fakeLinking{callback: linking.Result{Kind: linking.ShowErrorPage, Status: http.StatusBadRequest,
		Page: linking.Page{Problem: linking.ProblemOtherBrowser}}}
	rec = do(t, New(f), http.MethodGet, PathCallback+"?state=s", "", nil, nil)
	if f.gotCookie != "" || rec.Code != http.StatusBadRequest || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("without a cookie: got %q, status %d", f.gotCookie, rec.Code)
	}
	if !strings.Contains(rec.Body.String(), template.HTMLEscapeString(english.problems[linking.ProblemOtherBrowser])) {
		t.Error("the other-browser page does not explain itself")
	}
}

func TestRedirectIsCheckedLast(t *testing.T) {
	f := &fakeLinking{refuseRedirect: true, submit: linking.Result{Kind: linking.Redirect, Status: http.StatusSeeOther,
		Location: "https://evil.example.org/", SetBindCookie: "abc"}}
	rec := do(t, New(f), http.MethodPost, PathAuthorize, formType, strings.NewReader("address=x"), nil)
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Location") != "" || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("refused redirect: status %d, Location %q, Set-Cookie %q", rec.Code, rec.Header().Get("Location"), rec.Header().Get("Set-Cookie"))
	}
	if f.gotRedirect != "https://evil.example.org/" {
		t.Errorf("checked %q", f.gotRedirect)
	}
}

// TestPortsHTTPConstantsMatchNetHTTP pins the constants the application layers use instead of
// net/http.
func TestPortsHTTPConstantsMatchNetHTTP(t *testing.T) {
	for got, want := range map[any]any{
		ports.MethodGet: http.MethodGet, ports.MethodPost: http.MethodPost,
	} {
		if got != want {
			t.Errorf("%v != %v", got, want)
		}
	}
	for got, want := range map[int]int{
		ports.StatusOK: http.StatusOK, ports.StatusFound: http.StatusFound, ports.StatusSeeOther: http.StatusSeeOther,
		ports.StatusBadRequest: http.StatusBadRequest, ports.StatusUnauthorized: http.StatusUnauthorized,
		ports.StatusForbidden: http.StatusForbidden, ports.StatusNotFound: http.StatusNotFound,
		ports.StatusInternalServerError: http.StatusInternalServerError, ports.StatusBadGateway: http.StatusBadGateway,
		ports.StatusServiceUnavailable: http.StatusServiceUnavailable,
	} {
		if got != want {
			t.Errorf("%d != %d", got, want)
		}
	}
}
