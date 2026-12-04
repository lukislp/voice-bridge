package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigFrom(t *testing.T) {
	def := func(mode string) Config {
		return Config{Mode: mode, Addr: ":8080", KeySource: KeySourceEnv, EventPath: "/events"}
	}
	full := Config{Mode: "link", Addr: ":9000", KeySource: KeySourceFile, KeyDir: "/keys", KeySSMPath: "/voice-bridge/x",
		KeyTypes: "link,token,client-secret", ProfilePath: "/p.json", LinkHost: "voice.example.org", EventPath: "/alexa"}
	cases := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string
	}{
		{"skill defaults", map[string]string{"VB_FUNCTION": "skill"}, def("skill"), ""},
		{"link defaults", map[string]string{"VB_FUNCTION": "link"}, def("link"), ""},
		{"local defaults", map[string]string{"VB_FUNCTION": "local"}, def("local"), ""},
		{"everything", map[string]string{"VB_FUNCTION": "link", "VB_ADDR": ":9000", "VB_KEY_SOURCE": "file", "VB_KEY_DIR": "/keys",
			"VB_KEY_SSM_PATH": "/voice-bridge/x", "VB_KEY_TYPES": "link,token,client-secret", "VB_PROFILE_PATH": "/p.json",
			"VB_LINK_HOST": "voice.example.org", "AWS_LWA_PASS_THROUGH_PATH": "/alexa"}, full, ""},
		{"skill key types", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_TYPES": "token"},
			Config{Mode: "skill", Addr: ":8080", KeySource: KeySourceEnv, KeyTypes: "token", EventPath: "/events"}, ""},
		{"skill asks for more keys", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_TYPES": "link,token,client-secret"}, Config{}, "VB_KEY_TYPES"},
		{"link asks for fewer keys", map[string]string{"VB_FUNCTION": "link", "VB_KEY_TYPES": "token"}, Config{}, "VB_KEY_TYPES"},
		{"file source without dir", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_SOURCE": "file"}, Config{}, "VB_KEY_DIR"},
		{"ssm source without path", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_SOURCE": "ssm", "AWS_REGION": "eu-west-1"}, Config{}, "VB_KEY_SSM_PATH"},
		{"ssm source without region", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_SOURCE": "ssm", "VB_KEY_SSM_PATH": "/voice-bridge/x"}, Config{}, "AWS_REGION"},
		{"ssm source", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_SOURCE": "ssm", "VB_KEY_SSM_PATH": "/voice-bridge/x", "AWS_REGION": "eu-west-1", "VB_KEY_TYPES": "token"},
			Config{Mode: "skill", Addr: ":8080", KeySource: KeySourceSSM, KeySSMPath: "/voice-bridge/x", Region: "eu-west-1", KeyTypes: "token", EventPath: "/events"}, ""},
		{"unknown source", map[string]string{"VB_FUNCTION": "skill", "VB_KEY_SOURCE": "vault"}, Config{}, "VB_KEY_SOURCE"},
		{"no mode", map[string]string{}, Config{}, "VB_FUNCTION"},
		{"unknown mode", map[string]string{"VB_FUNCTION": "both"}, Config{}, "VB_FUNCTION"},
		{"mode is case sensitive", map[string]string{"VB_FUNCTION": "Skill"}, Config{}, "VB_FUNCTION"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := configFrom(getenvFrom(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("config = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBuildRefusesAnotherLinkHost(t *testing.T) {
	cfg := Config{Mode: ModeLink, Addr: ":8080", KeySource: KeySourceEnv, EventPath: "/events", LinkHost: "other.example.org"}
	if _, err := build(cfg, testDeps(idleUpstream{})); err == nil || !strings.Contains(err.Error(), "VB_LINK_HOST") {
		t.Fatalf("err = %v", err)
	}
	cfg.LinkHost = "voice.studyatrium.app"
	if _, err := build(cfg, testDeps(idleUpstream{})); err != nil {
		t.Fatalf("the profile's own host: %v", err)
	}
}
func TestDescribeNamesNoSecrets(t *testing.T) {
	got := describe(Config{Mode: "link", Addr: ":8080", KeyDir: "/secret/dir", ProfilePath: "/secret/p.json"})
	if got != "mode=link addr=:8080" {
		t.Errorf("describe = %q", got)
	}
}

// status requests a path and returns the status code.
func status(t *testing.T, h http.Handler, method, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader("")))
	return rec.Code
}

func TestBuildRoutesPerMode(t *testing.T) {
	cases := []struct {
		mode   string
		oauth  bool // the link routes are served
		events bool // /events is served
	}{
		{ModeSkill, false, true},
		{ModeLink, true, false},
		{ModeLocal, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			h, err := build(Config{Mode: tc.mode, KeySource: KeySourceEnv, EventPath: "/events"}, testDeps(idleUpstream{}))
			if err != nil {
				t.Fatal(err)
			}
			authorize := status(t, h, http.MethodGet, "/oauth/authorize")
			if tc.oauth && authorize != http.StatusBadRequest {
				t.Errorf("/oauth/authorize = %d, want the error page's 400", authorize)
			}
			if !tc.oauth && authorize != http.StatusNotFound {
				t.Errorf("/oauth/authorize = %d, want 404: this mode has no link routes", authorize)
			}
			for _, p := range []string{"/oauth/callback", "/oauth/token"} {
				if got := status(t, h, http.MethodGet, p); tc.oauth == (got == http.StatusNotFound) {
					t.Errorf("%s = %d (link routes served: %v)", p, got, tc.oauth)
				}
			}
			// An event with a body that fails verification is 403 where the route exists.
			ev := status(t, h, http.MethodPost, "/events")
			if tc.events && ev != http.StatusForbidden {
				t.Errorf("/events = %d, want 403 for an unverifiable request", ev)
			}
			if !tc.events && ev != http.StatusNotFound {
				t.Errorf("/events = %d, want 404: link mode has no event route", ev)
			}
			if got := status(t, h, http.MethodGet, "/healthz"); got != http.StatusOK {
				t.Errorf("/healthz = %d", got)
			}
		})
	}
}

// TestHealthzReportsMissingKeys: without keys the health check answers 503 in every mode, so the
// Lambda Web Adapter's readiness check fails the start (a function error the alarm counts) and the
// status page sees it; with keys it is 200 (TestBuildModes).
func TestHealthzReportsMissingKeys(t *testing.T) {
	for _, mode := range []string{ModeSkill, ModeLink, ModeLocal} {
		t.Run(mode, func(t *testing.T) {
			deps := testDeps(idleUpstream{})
			deps.Environ = func() []string { return nil }
			h, err := build(Config{Mode: mode, KeySource: KeySourceEnv, EventPath: "/events"}, deps)
			if err != nil {
				t.Fatal(err)
			}
			if got := status(t, h, http.MethodGet, "/healthz"); got != http.StatusServiceUnavailable {
				t.Errorf("/healthz without keys = %d, want 503", got)
			}
		})
	}
}

// TestBuildWithTheSSMKeySource: the wiring accepts the ssm source in every mode. Building makes no
// request: the source reads the parameters on the first key use, which this test never reaches.
func TestBuildWithTheSSMKeySource(t *testing.T) {
	for _, mode := range []string{ModeSkill, ModeLink, ModeLocal} {
		t.Run(mode, func(t *testing.T) {
			cfg := Config{Mode: mode, KeySource: KeySourceSSM, KeySSMPath: "/voice-bridge/studyatrium", Region: "eu-west-1", EventPath: "/events"}
			if _, err := build(cfg, testDeps(idleUpstream{})); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBuildEventPath(t *testing.T) {
	h, err := build(Config{Mode: ModeSkill, KeySource: KeySourceEnv, EventPath: "/alexa/skill"}, testDeps(idleUpstream{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := status(t, h, http.MethodPost, "/alexa/skill"); got != http.StatusForbidden {
		t.Errorf("custom path = %d", got)
	}
	if got := status(t, h, http.MethodPost, "/events"); got != http.StatusNotFound {
		t.Errorf("default path = %d, want 404", got)
	}
	if got := status(t, h, http.MethodGet, "/alexa/skill"); got != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d, want 405", got)
	}
}

func TestBuildFailures(t *testing.T) {
	dir := t.TempDir()
	badProfile := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badProfile, []byte(`{"app_id":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		cfg  Config
	}{
		{"profile file missing", Config{Mode: ModeLocal, EventPath: "/events", ProfilePath: filepath.Join(dir, "none.json")}},
		{"profile file invalid", Config{Mode: ModeLocal, EventPath: "/events", ProfilePath: badProfile}},
		{"key dir missing", Config{Mode: ModeSkill, EventPath: "/events", KeySource: KeySourceFile, KeyDir: filepath.Join(dir, "nokeys")}},
		{"ssm path malformed", Config{Mode: ModeSkill, EventPath: "/events", KeySource: KeySourceSSM, KeySSMPath: "voice-bridge/x/", Region: "eu-west-1"}},
		{"ssm region malformed", Config{Mode: ModeSkill, EventPath: "/events", KeySource: KeySourceSSM, KeySSMPath: "/voice-bridge/x", Region: "nowhere"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := build(tc.cfg, testDeps(idleUpstream{})); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestLoadProfile(t *testing.T) {
	p, err := loadProfile(Config{Mode: ModeLocal, ProfilePath: writeProfile(t)})
	if err != nil || p.SkillID != testSkillID || p.Alexa.RedirectURIs[0] != testRedirect {
		t.Fatalf("override = %+v, err = %v", p, err)
	}
	p, err = loadProfile(Config{Mode: ModeSkill})
	if err != nil || p.SkillID == testSkillID || p.AppID != "studyatrium" {
		t.Fatalf("built-in profile = %+v, err = %v", p, err)
	}
}
func TestBuildFromKeyDirectory(t *testing.T) {
	dir := t.TempDir()
	for typ, content := range map[string]string{"token": keyB64(0x22), "link": keyB64(0x11), "client-secret": testSecret} {
		if err := os.MkdirAll(filepath.Join(dir, typ), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, typ, "k1"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	deps := testDeps(idleUpstream{})
	deps.Environ = func() []string { return nil } // the keys must come from the directory
	h, err := build(Config{Mode: ModeLink, EventPath: "/events", KeySource: KeySourceFile, KeyDir: dir}, deps)
	if err != nil {
		t.Fatal(err)
	}
	// Without keys the token endpoint is 503; with the directory it reaches client authentication.
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader("grant_type=refresh_token"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("token endpoint = %d, want 401 from client authentication", rec.Code)
	}
}

func TestBuildWithoutKeysAnswers503(t *testing.T) {
	deps := testDeps(idleUpstream{})
	deps.Environ = func() []string { return nil }
	h, err := build(Config{Mode: ModeLink, EventPath: "/events"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader("grant_type=refresh_token"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("token endpoint without keys = %d, want 503", rec.Code)
	}
}

func TestSkillModeNeedsOnlyTheTokenKey(t *testing.T) {
	deps := testDeps(idleUpstream{})
	deps.Environ = func() []string { return []string{"VB_KEY_TOKEN__k1=" + keyB64(0x22)} }
	h, err := build(Config{Mode: ModeSkill, EventPath: "/events"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	// A request that fails verification is rejected before any key is read; this only
	// proves the handler is wired. The key set itself is exercised by the end-to-end test.
	if got := status(t, h, http.MethodPost, "/events"); got != http.StatusForbidden {
		t.Errorf("/events = %d", got)
	}
}

func TestProductionDeps(t *testing.T) {
	d, err := productionDeps()
	if err != nil {
		t.Fatal(err)
	}
	if d.Environ == nil || d.Clock == nil || d.Random == nil || d.Upstream == nil {
		t.Fatalf("deps = %+v", d)
	}
}

func TestRunRefusesBadConfiguration(t *testing.T) {
	err := run(context.Background(), getenvFrom(map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "VB_FUNCTION") {
		t.Fatalf("err = %v", err)
	}
	err = run(context.Background(), getenvFrom(map[string]string{"VB_FUNCTION": "local", "VB_PROFILE_PATH": "/nonexistent/profile.json"}))
	if err == nil || !strings.Contains(err.Error(), "mode=local") || strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("a startup failure names the mode and never a path: %v", err)
	}
}

func TestServeStopsWhenTheContextEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("up")) }))
	}()
	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve = %v, want nil after a clean shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestServeReportsAClosedListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	_ = ln.Close()
	if err := serve(context.Background(), ln, http.NotFoundHandler()); err == nil {
		t.Fatal("want an error")
	}
}
