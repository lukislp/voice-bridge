package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/adapters/awsrotate"
)

type staticCreds struct{}

func (staticCreds) Credentials(context.Context) (awsrotate.Credentials, error) {
	return awsrotate.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", SessionToken: "tok"}, nil //nolint:gosec // G101: documentation placeholders, TEST ONLY
}

type noSleep struct{}

func (noSleep) Sleep(context.Context, time.Duration) error { return nil }

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

// ssmFake is a Parameter Store that holds the kids it is given and records the writes.
type ssmFake struct {
	mu     sync.Mutex
	kids   map[string][]string // key type -> kids
	writes []string
}

func (f *ssmFake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Header.Get("X-Amz-Target") {
	case "AmazonSSM.DescribeParameters":
		var req struct {
			ParameterFilters []struct{ Values []string }
		}
		_ = json.Unmarshal(body, &req)
		dir := req.ParameterFilters[0].Values[0]
		typ := dir[strings.LastIndex(dir, "/")+1:]
		var params []map[string]string
		for _, k := range f.kids[typ] {
			params = append(params, map[string]string{"Name": dir + "/" + k, "Type": "SecureString"})
		}
		out, _ := json.Marshal(map[string]any{"Parameters": params})
		_, _ = w.Write(out)
	case "AmazonSSM.PutParameter":
		var m struct{ Name string }
		_ = json.Unmarshal(body, &m)
		f.writes = append(f.writes, "put "+m.Name)
		parts := strings.Split(m.Name, "/")
		f.kids[parts[len(parts)-2]] = append(f.kids[parts[len(parts)-2]], parts[len(parts)-1])
		_, _ = w.Write([]byte(`{"Version":1}`))
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func testEnv(t *testing.T, f *ssmFake) environment {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	return environment{
		clock:    fixedClock{time.Date(2027, 3, 1, 3, 17, 0, 0, time.UTC)},
		sleeper:  noSleep{},
		random:   zeros{},
		awsCreds: staticCreds{},
		awsOpts:  []awsrotate.Option{awsrotate.WithTestEndpoint(srv.URL, pool)},
	}
}

func dueKids() map[string][]string {
	return map[string][]string{"link": {"2026120103-1"}, "token": {"2026120103-1"}}
}

func parse(t *testing.T, args ...string) runConfig {
	t.Helper()
	cfg, err := parseRun(args, func(string) string { return "" }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestParseRunDefaultsToADryRun(t *testing.T) {
	cfg := parse(t, "-app", "studyatrium")
	if !cfg.DryRun || cfg.Region != "eu-west-1" || cfg.KeyPathPrefix != "/voice-bridge" || cfg.Lead != 72*time.Hour || cfg.Force != "none" {
		t.Errorf("cfg = %+v", cfg)
	}
	if got := parse(t, "-app", "studyatrium", "-dry-run=false", "-force", "token", "-lead-hours", "2"); got.DryRun || got.Force != "token" || got.Lead != 2*time.Hour {
		t.Errorf("cfg = %+v", got)
	}
}

func TestParseRunRefusesBadInput(t *testing.T) {
	for name, args := range map[string][]string{
		"no app":              {},
		"app with a slash":    {"-app", "a/b"},
		"upper case app":      {"-app", "App"},
		"force the secret":    {"-app", "ab", "-force", "client-secret"},
		"lead below minimum":  {"-app", "ab", "-lead-hours", "1"},
		"lead above maximum":  {"-app", "ab", "-lead-hours", "721"},
		"bad region":          {"-app", "ab", "-region", "nowhere"},
		"bad prefix":          {"-app", "ab", "-key-path-prefix", "voice-bridge/"},
		"positional argument": {"-app", "ab", "extra"},
		"unknown flag":        {"-app", "ab", "-edge-host", "x"},
	} {
		if _, err := parseRun(args, func(string) string { return "" }, io.Discard); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDryRunReportsThePlanAndWritesNothing(t *testing.T) {
	f := &ssmFake{kids: dueKids()}
	var out, errOut bytes.Buffer
	summary := filepath.Join(t.TempDir(), "summary.md")
	cfg := parse(t, "-app", "studyatrium", "-summary-file", summary)
	code := runRotation(context.Background(), cfg, testEnv(t, f), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if len(f.writes) != 0 {
		t.Errorf("a dry run wrote: %v", f.writes)
	}
	if !strings.Contains(out.String(), "planned: stage token kid 2027030404-1") {
		t.Errorf("output:\n%s", out.String())
	}
	md, err := os.ReadFile(summary) //nolint:gosec // G304: a path in the test's own temporary directory
	if err != nil || !strings.Contains(string(md), "Key rotation for studyatrium (dry run)") {
		t.Errorf("summary %q, err %v", md, err)
	}
}

func TestActingRunStagesAndASecondRunIsQuiet(t *testing.T) {
	f := &ssmFake{kids: dueKids()}
	env := testEnv(t, f)
	cfg := parse(t, "-app", "studyatrium", "-dry-run=false")
	var out, errOut bytes.Buffer
	if code := runRotation(context.Background(), cfg, env, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if len(f.writes) != 2 || f.writes[0] != "put /voice-bridge/studyatrium/link/2027030404-1" || f.writes[1] != "put /voice-bridge/studyatrium/token/2027030404-1" {
		t.Fatalf("writes = %v", f.writes)
	}
	out.Reset()
	if code := runRotation(context.Background(), cfg, env, &out, &errOut); code != 0 || len(f.writes) != 2 {
		t.Errorf("second run: exit %d, writes %v\n%s", code, f.writes, out.String())
	}
}

func TestAnAlertExitsOne(t *testing.T) {
	f := &ssmFake{kids: map[string][]string{"link": {"2026120103-1"}, "token": {"2026123099-1"}}}
	var out, errOut bytes.Buffer
	cfg := parse(t, "-app", "studyatrium")
	if code := runRotation(context.Background(), cfg, testEnv(t, f), &out, &errOut); code != 1 {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
}

func TestRealMainUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, args := range [][]string{nil, {"unknown"}, {"run"}, {"alert"}} {
		if code := realMain(context.Background(), args, func(string) string { return "" }, &out, &errOut); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestParseAlertAndText(t *testing.T) {
	good := []string{"-app", "studyatrium", "-alarm-topic-arn", "arn:aws:sns:eu-west-1:123456789012:voice-bridge-studyatrium-alarms", "-run-url", "https://github.com/lukislp/voice-bridge/actions/runs/42"}
	cfg, err := parseAlert(good, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	subject, message := alertText(cfg)
	if !strings.Contains(subject, "studyatrium") || message != "key rotation for studyatrium failed in run https://github.com/lukislp/voice-bridge/actions/runs/42" {
		t.Errorf("%q %q", subject, message)
	}
	for _, bad := range [][]string{
		{"-app", "studyatrium", "-run-url", "https://github.com/o/r/actions/runs/1"},
		{"-app", "studyatrium", "-alarm-topic-arn", "x", "-run-url", "https://evil.example/o/r/actions/runs/1"},
		{"-app", "X", "-alarm-topic-arn", "x", "-run-url", "https://github.com/o/r/actions/runs/1"},
	} {
		if _, err := parseAlert(bad, io.Discard); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
