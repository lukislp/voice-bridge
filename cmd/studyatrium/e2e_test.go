package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// userServer is a fake StudyAtrium server of one user, implemented as an in-process
// ports.Upstream: no network is used. It speaks the link.v1 contract and a part of the
// StudyAtrium API.
type userServer struct {
	t *testing.T

	mu         sync.Mutex
	challenge  string // the code_challenge the bridge sent to the connect page
	verifier   string // the PKCE verifier the bridge sent with the exchange
	exchanged  int
	apiCalls   []ports.ServerCall
	badRequest []string
}

func (s *userServer) complain(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.badRequest = append(s.badRequest, msg)
}

func (s *userServer) setChallenge(c string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.challenge = c
}

func reply(status int, body string) (ports.ServerReply, error) {
	return ports.ServerReply{Status: status, Body: []byte(body)}, nil
}

func (s *userServer) Call(_ context.Context, call ports.ServerCall) (ports.ServerReply, error) {
	s.mu.Lock()
	s.apiCalls = append(s.apiCalls, call)
	challenge := s.challenge
	s.mu.Unlock()
	if call.Origin.String() != testServerURL {
		return ports.ServerReply{}, ports.ErrServerUnreachable
	}
	authorized := call.APIKeyHeader == "X-Api-Key" && call.APIKey == testAPIKey
	switch call.Method + " " + call.Path {
	case "GET /api/system/version":
		return reply(200, `{"version":"9.9.9","timeZone":"Europe/Vienna"}`)
	case "GET /api/auth/oauth-clients/studyatrium-alexa":
		return reply(200, `{"clientId":"studyatrium-alexa"}`)
	case "POST /api/auth/assertion-exchange":
		var body struct {
			ClientID     string `json:"clientId"`
			Assertion    string `json:"assertion"`
			CodeVerifier string `json:"codeVerifier"`
		}
		if err := json.Unmarshal(call.Body, &body); err != nil || body.ClientID != "studyatrium-alexa" ||
			body.Assertion != testAssertion || challenge == "" || core.S256(body.CodeVerifier) != challenge {
			s.complain("assertion exchange refused")
			return reply(400, `{"error":"invalid_grant"}`)
		}
		s.mu.Lock()
		s.exchanged++
		s.verifier = body.CodeVerifier
		s.mu.Unlock()
		return reply(200, `{"userId":42,"apiKey":"`+testAPIKey+`"}`)
	case "GET /api/auth/whoami":
		if !authorized {
			return reply(401, `{}`)
		}
		return reply(200, `{"id":42}`)
	case "GET /api/metrics/summary":
		if !authorized {
			return reply(401, `{}`)
		}
		return reply(200, `{"currentSemester":{"number":2,"courseCount":3,"courses":[`+
			`{"courseId":1,"courseName":"Maths"},{"courseId":2,"courseName":"Physics"},{"courseId":3,"courseName":"Chemistry"}]}}`)
	}
	s.complain("unexpected call " + call.Method + " " + call.Path)
	return reply(404, `{}`)
}

// transcript keeps every response of the flow, for the privacy assertions.
type transcript struct {
	bodies  []string
	headers []string
}

func (tr *transcript) add(resp *http.Response, body []byte, skipLocation bool) {
	tr.bodies = append(tr.bodies, string(body))
	for name, values := range resp.Header {
		if skipLocation && name == "Location" {
			continue
		}
		for _, v := range values {
			tr.headers = append(tr.headers, name+": "+v)
		}
	}
}

type flow struct {
	t      *testing.T
	base   string
	client *http.Client
	tr     *transcript
}

func (fl *flow) do(req *http.Request, skipLocation bool) (*http.Response, []byte) {
	fl.t.Helper()
	resp, err := fl.client.Do(req)
	if err != nil {
		fl.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fl.t.Fatal(err)
	}
	fl.tr.add(resp, body, skipLocation)
	return resp, body
}

func (fl *flow) get(path string, skipLocation bool) (*http.Response, []byte) {
	fl.t.Helper()
	req, err := http.NewRequest(http.MethodGet, fl.base+path, nil)
	if err != nil {
		fl.t.Fatal(err)
	}
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	return fl.do(req, skipLocation)
}

func (fl *flow) postForm(path string, form url.Values, user, secret string, skipLocation bool) (*http.Response, []byte) {
	fl.t.Helper()
	req, err := http.NewRequest(http.MethodPost, fl.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		fl.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if path == "/oauth/authorize" {
		// What the edge forwards for a post from the link page itself.
		req.Header.Set("Origin", "https://voice.studyatrium.app")
	}
	if user != "" {
		req.SetBasicAuth(url.QueryEscape(user), url.QueryEscape(secret))
	}
	return fl.do(req, skipLocation)
}

func (fl *flow) postJSON(path string, body []byte) (*http.Response, []byte) {
	fl.t.Helper()
	req, err := http.NewRequest(http.MethodPost, fl.base+path, bytes.NewReader(body))
	if err != nil {
		fl.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return fl.do(req, false)
}

type tokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

func (fl *flow) tokenRequest(form url.Values) tokens {
	fl.t.Helper()
	resp, body := fl.postForm("/oauth/token", form, testClientID, testSecret, false)
	if resp.StatusCode != http.StatusOK {
		fl.t.Fatalf("token endpoint = %d %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		fl.t.Errorf("token content type = %q", ct)
	}
	var tk tokens
	if err := json.Unmarshal(body, &tk); err != nil {
		fl.t.Fatal(err)
	}
	if tk.TokenType != "bearer" || tk.ExpiresIn != 3600 || tk.AccessToken == "" || tk.RefreshToken == "" {
		fl.t.Fatalf("tokens = %+v", tk)
	}
	return tk
}

// eventResult is the part of a skill response the end-to-end test reads.
type eventResult struct {
	Status int
	Speech string
	Card   string
}

// event sends an Alexa IntentRequest to the event route.
func (fl *flow) event(clock fixedClock, skillID, intent, locale, accessToken string) eventResult {
	fl.t.Helper()
	user := map[string]any{"userId": "amzn1.ask.account.x", "accessToken": accessToken}
	env := map[string]any{
		"version": "1.0",
		"session": map[string]any{"new": true, "sessionId": "s1", "application": map[string]any{"applicationId": skillID}, "user": user},
		"context": map[string]any{"System": map[string]any{"application": map[string]any{"applicationId": skillID}, "user": user}},
		"request": map[string]any{"type": "IntentRequest", "requestId": "r1", "locale": locale,
			"timestamp": clock.now.Format("2006-01-02T15:04:05Z"), "intent": map[string]any{"name": intent}},
	}
	body, err := json.Marshal(env)
	if err != nil {
		fl.t.Fatal(err)
	}
	resp, out := fl.postJSON("/events", body)
	res := eventResult{Status: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		return res
	}
	var parsed struct {
		Response struct {
			OutputSpeech struct {
				Text string `json:"text"`
			} `json:"outputSpeech"`
			Card *struct {
				Type string `json:"type"`
			} `json:"card"`
		} `json:"response"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		fl.t.Fatalf("response %s: %v", out, err)
	}
	res.Speech = parsed.Response.OutputSpeech.Text
	if parsed.Response.Card != nil {
		res.Card = parsed.Response.Card.Type
	}
	return res
}
func TestEndToEndLinkingAndSkillRequest(t *testing.T) {
	user := &userServer{t: t}
	clock := newClock()
	cfg, err := configFrom(getenvFrom(map[string]string{
		"VB_FUNCTION": "local", "VB_PROFILE_PATH": writeProfile(t),
	}))
	if err != nil {
		t.Fatal(err)
	}
	deps := testDeps(user)
	deps.Clock = clock
	handler, err := build(cfg, deps)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	fl := &flow{t: t, base: srv.URL, tr: &transcript{}, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}

	const assistantState = "alexa-state-0001"
	assistantVerifier := strings.Repeat("abcde12345", 5)
	challenge := core.S256(assistantVerifier)
	authorize := url.Values{
		"response_type": {"code"}, "client_id": {testClientID}, "redirect_uri": {testRedirect},
		"state": {assistantState}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}

	// 1. The authorize page.
	resp, body := fl.get("/oauth/authorize?"+authorize.Encode(), false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize = %d %s", resp.StatusCode, body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q", csp)
	}
	for _, want := range []string{`name="address"`, `value="` + assistantState + `"`, `<html lang="de">`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the address page lacks %s", want)
		}
	}

	// 2. The user types the address; the bridge probes the server and sends the browser there.
	form := url.Values{"address": {"Study.MyServer.org"}}
	for k, v := range authorize {
		form[k] = v
	}
	// A post that does not come from the link page itself is refused and sets no cookie.
	foreign, err := http.NewRequest(http.MethodPost, fl.base+"/oauth/authorize", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	foreign.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	foreign.Header.Set("Origin", "https://evil.example.com")
	resp, _ = fl.do(foreign, true)
	if resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 || resp.Header.Get("Location") != "" {
		t.Fatalf("cross-site submit = %d, cookies %v", resp.StatusCode, resp.Cookies())
	}
	resp, _ = fl.postForm("/oauth/authorize", form, "", "", true)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("submit = %d", resp.StatusCode)
	}
	connect, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := connect.Scheme + "://" + connect.Host + connect.Path; got != testServerURL+"/connect/client/studyatrium-alexa" {
		t.Fatalf("connect URL = %q", got)
	}
	cq := connect.Query()
	if cq.Get("redirect_uri") != "https://voice.studyatrium.app/oauth/callback" || cq.Get("code_challenge_method") != "S256" {
		t.Fatalf("connect query = %v", cq)
	}
	state := cq.Get("state")
	user.setChallenge(cq.Get("code_challenge"))
	var bind *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "__Host-vb_bind" {
			bind = ck
		}
	}
	if bind == nil || !bind.Secure || !bind.HttpOnly || bind.Path != "/" || bind.MaxAge != 600 || bind.SameSite != http.SameSiteLaxMode {
		t.Fatalf("binding cookie = %+v", bind)
	}

	// 3. The user signs in on their server; the server sends the browser back with an assertion.
	cb := url.Values{"state": {state}, "assertion": {testAssertion}}
	callback := func(cookie *http.Cookie) *http.Response {
		req, err := http.NewRequest(http.MethodGet, fl.base+"/oauth/callback?"+cb.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		r, _ := fl.do(req, false)
		return r
	}
	// The link hijack of review round 1: the connect URL opened in another browser (no
	// cookie, or that browser's own cookie) is refused before the assertion is exchanged.
	for _, other := range []*http.Cookie{nil, {Name: bind.Name, Value: strings.Repeat("A", 43)}} { //nolint:gosec // a cookie the test sends, not one it sets
		if r := callback(other); r.StatusCode != http.StatusBadRequest || r.Header.Get("Location") != "" {
			t.Fatalf("callback from another browser = %d %q", r.StatusCode, r.Header.Get("Location"))
		}
	}
	if user.exchanged != 0 {
		t.Fatalf("another browser got the assertion exchanged")
	}
	resp = callback(&http.Cookie{Name: bind.Name, Value: bind.Value}) //nolint:gosec // a cookie the test sends, not one it sets
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("callback = %d", resp.StatusCode)
	}
	if cleared := resp.Header.Get("Set-Cookie"); !strings.HasPrefix(cleared, "__Host-vb_bind=;") || !strings.Contains(cleared, "Max-Age=0") {
		t.Errorf("the binding cookie is not cleared: %q", cleared)
	}
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Scheme + "://" + back.Host + back.Path; got != testRedirect {
		t.Fatalf("callback redirects to %q, want the assistant", got)
	}
	if back.Query().Get("state") != assistantState || back.Query().Get("code") == "" {
		t.Fatalf("callback location = %q", back)
	}
	if user.exchanged != 1 {
		t.Fatalf("assertion exchanged %d times", user.exchanged)
	}

	// 4. The assistant redeems the code.
	tk := fl.tokenRequest(url.Values{
		"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")},
		"redirect_uri": {testRedirect}, "code_verifier": {assistantVerifier},
	})

	// 5. A voice request: the skill counts the courses on the user's server, in German.
	ev := fl.event(clock, testSkillID, "CoursesIntent", "de-DE", tk.AccessToken)
	if ev.Status != http.StatusOK || !strings.HasPrefix(ev.Speech, "Im 2. Semester hast du 3 Kurse.") || ev.Card != "" {
		t.Fatalf("event = %+v", ev)
	}

	// 6. Refresh gives new tokens that work.
	rt := fl.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tk.RefreshToken}})
	if rt.AccessToken == tk.AccessToken || rt.RefreshToken == tk.RefreshToken {
		t.Error("refresh must issue new tokens")
	}
	ev = fl.event(clock, testSkillID, "CoursesIntent", "en-US", rt.AccessToken)
	if ev.Status != http.StatusOK || !strings.HasPrefix(ev.Speech, "You have 3 courses in semester 2.") {
		t.Fatalf("event after refresh = %+v", ev)
	}
	// en-GB goes through the same function and answers in English (audit C6).
	ev = fl.event(clock, testSkillID, "CoursesIntent", "en-GB", rt.AccessToken)
	if ev.Status != http.StatusOK || !strings.HasPrefix(ev.Speech, "You have 3 courses in semester 2.") {
		t.Fatalf("en-GB event = %+v", ev)
	}
	// Help works without a link, with the linking card (audit C5).
	ev = fl.event(clock, testSkillID, "AMAZON.HelpIntent", "en-GB", "")
	if ev.Status != http.StatusOK || !strings.HasPrefix(ev.Speech, "Study Atrium answers questions") || ev.Card != "LinkAccount" {
		t.Fatalf("unlinked help = %+v", ev)
	}

	// A code is single use by lifetime only, but a replay with a wrong verifier fails.
	resp, body = fl.postForm("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")},
		"redirect_uri": {testRedirect}, "code_verifier": {strings.Repeat("z", 50)},
	}, testClientID, testSecret, false)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "invalid_grant") {
		t.Errorf("replay with a wrong verifier = %d %s", resp.StatusCode, body)
	}

	// An access token for another skill id is refused outright (no response at all).
	if ev := fl.event(clock, "amzn1.ask.skill.other", "CoursesIntent", "en-US", tk.AccessToken); ev.Status != http.StatusForbidden {
		t.Errorf("a request for another skill = %+v, want 403", ev)
	}
	// A token the bridge never issued asks to link again.
	if ev := fl.event(clock, testSkillID, "CoursesIntent", "en-US", "not-a-token"); ev.Status != http.StatusOK || ev.Card != "LinkAccount" {
		t.Errorf("garbage token: %+v", ev)
	}

	if len(user.badRequest) != 0 {
		t.Errorf("the fake server saw bad requests: %v", user.badRequest)
	}

	// Privacy claim 4 (ADR 0001, section 10.2): nothing the bridge sent to a browser or to the
	// assistant contains the API key, the assertion or the server's address. The one place
	// that names the server is the redirect to its connect page (skipped above).
	if user.verifier == "" || strings.Contains(connect.String(), user.verifier) {
		t.Fatalf("server verifier %q missing or in the connect URL", user.verifier)
	}
	secrets := []string{testAPIKey, testAssertion, "study.myserver.org", "Study.MyServer.org", assistantVerifier, user.verifier}
	for _, s := range secrets {
		for _, b := range fl.tr.bodies {
			if strings.Contains(b, s) {
				t.Errorf("a response body contains %q: %.200s", s, b)
			}
		}
		for _, h := range fl.tr.headers {
			if strings.Contains(h, s) {
				t.Errorf("a response header contains %q: %s", s, h)
			}
		}
	}
	if len(fl.tr.bodies) < 8 {
		t.Errorf("transcript has only %d responses", len(fl.tr.bodies))
	}
}
