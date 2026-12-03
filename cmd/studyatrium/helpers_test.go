package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium"
)

const (
	testSkillID   = "amzn1.ask.skill.e2e-skill-id"
	testClientID  = "voice-bridge-studyatrium"
	testSecret    = "e2e-client-secret-0123456789" //nolint:gosec // a test value
	testRedirect  = "https://layla.amazon.com/api/skill/link/E2E"
	testServerURL = "https://study.myserver.org"
	testAPIKey    = "sk_e2e_secret_api_key_0001" //nolint:gosec // a test value
	testAssertion = "assertion-e2e-0001-from-the-server"
)

// getenvFrom is an environment lookup over a map.
func getenvFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// fixedClock is a clock that stands still.
type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func newClock() fixedClock {
	return fixedClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
}

// countingRandom is a deterministic io.Reader, safe for concurrent use.
type countingRandom struct {
	mu sync.Mutex
	n  byte
}

func (r *countingRandom) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range p {
		r.n++
		p[i] = r.n
	}
	return len(p), nil
}

// idleUpstream answers every call as unreachable.
type idleUpstream struct{}

func (idleUpstream) Call(context.Context, ports.ServerCall) (ports.ServerReply, error) {
	return ports.ServerReply{}, ports.ErrServerUnreachable
}

// keyB64 returns 32 bytes of b as standard base64 (44 characters).
func keyB64(b byte) string {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	return base64.StdEncoding.EncodeToString(k)
}

// testEnviron holds the key variables of the tests.
func testEnviron() []string {
	return []string{
		"VB_KEY_LINK__k1=" + keyB64(0x11),
		"VB_KEY_TOKEN__k1=" + keyB64(0x22),
		"VB_KEY_CLIENT_SECRET__k1=" + testSecret,
		"UNRELATED=value",
	}
}

// writeProfile writes the built-in profile with a test skill id and a test redirect URI.
func writeProfile(t *testing.T) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(studyatrium.Profile(), &m); err != nil {
		t.Fatal(err)
	}
	m["skill_id"] = testSkillID
	m["alexa"].(map[string]any)["redirect_uris"] = []string{testRedirect}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func testDeps(up ports.Upstream) Deps {
	return Deps{
		Environ:  func() []string { return testEnviron() },
		Clock:    newClock(),
		Random:   &countingRandom{},
		Upstream: up,
	}
}
