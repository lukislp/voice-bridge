package voice

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // the tests load zones by name on every host

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

const (
	testSkillID = "amzn1.ask.skill.test-skill-id"
	testOrigin  = "https://study.myserver.org"
	testAPIKey  = "sk_test_api_key_0001" //nolint:gosec // a test value
)

const baseProfile = `{
  "app_id": "exampleapp",
  "platform": "alexa",
  "display_name": "Example App",
  "skill_id": "` + testSkillID + `",
  "link_host": "voice.example.org",
  "alexa": {
    "client_id": "voice-bridge-exampleapp",
    "redirect_uris": ["https://layla.amazon.com/api/skill/link/VENDOR"],
    "client_auth": "basic"
  },
  "server": {
    "client_id": "exampleapp-alexa",
    "paths": {
      "connect": "/connect/client/{client_id}",
      "client_info": "/api/auth/oauth-clients/{client_id}",
      "exchange": "/api/auth/assertion-exchange",
      "whoami": "/api/auth/whoami",
      "version": "/api/system/version"
    },
    "api_key_header": "X-Api-Key",
    "ports": [443],
    "hosts": {"allow": [], "deny": []},
    "max_origin_length": 200
  },
  "locales": {"supported": ["de-DE", "en-US", "en-GB"], "fallback": "en-US"},
  "default_time_zone": "Europe/Berlin",
  "timeouts": {"server_call_ms": 3000, "request_budget_ms": 6000, "refresh_budget_ms": 2500, "token_deadline_ms": 4000, "link_budget_ms": 8000}
}`

func profileWith(t *testing.T, mutate func(m map[string]any)) *core.Profile {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(baseProfile), &m); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.ParseProfile(data)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	return p
}

type fixedClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *fixedClock {
	return &fixedClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// countingRandom is a deterministic io.Reader.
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

type fakeKeys struct {
	mu  sync.Mutex
	set ports.KeySet
	err error
}

func (k *fakeKeys) KeySet(context.Context) (ports.KeySet, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.set, k.err
}

func fill(b byte) []byte {
	out := make([]byte, core.KeyLen)
	for i := range out {
		out[i] = b
	}
	return out
}

func keySet(t *testing.T, p *core.Profile, withLink, withToken bool) ports.KeySet {
	t.Helper()
	var link, token *core.KeyRing
	var err error
	if withLink {
		if link, err = core.NewKeyRing(core.PurposeLink, map[string][]byte{"k1": fill(0x11)}); err != nil {
			t.Fatal(err)
		}
	}
	if withToken {
		if token, err = core.NewKeyRing(core.PurposeToken, map[string][]byte{"k1": fill(0x22)}); err != nil {
			t.Fatal(err)
		}
	}
	sealer, err := core.NewSealer(p.Instance(), link, token)
	if err != nil {
		t.Fatal(err)
	}
	return ports.KeySet{Sealer: sealer}
}

// fakeSkill records what the core hands to a skill and answers as told.
type fakeSkill struct {
	mu       sync.Mutex
	resp     ports.SkillResponse
	err      error
	panicVal any
	run      func(ctx context.Context, server ports.ServerClient)
	reqs     []ports.SkillRequest
	servers  []ports.ServerClient
	ctxs     []context.Context
	linkFree map[string]bool
}

func (s *fakeSkill) Handle(ctx context.Context, req ports.SkillRequest, server ports.ServerClient) (ports.SkillResponse, error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.servers = append(s.servers, server)
	s.ctxs = append(s.ctxs, ctx)
	resp, err, pv, run := s.resp, s.err, s.panicVal, s.run
	s.mu.Unlock()
	if pv != nil {
		panic(pv)
	}
	if run != nil {
		run(ctx, server)
	}
	return resp, err
}

// LinkFree answers for the intents listed in linkFree.
func (s *fakeSkill) LinkFree(intent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkFree[intent]
}

// Notice names the locale and the notice, so a test sees which one was spoken.
func (s *fakeSkill) Notice(locale string, n ports.Notice) string {
	return "notice:" + locale + ":" + string(n)
}

func (s *fakeSkill) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func (s *fakeSkill) last(t *testing.T) ports.SkillRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reqs) == 0 {
		t.Fatal("the skill was not called")
	}
	return s.reqs[len(s.reqs)-1]
}

type fakeUpstream struct {
	mu    sync.Mutex
	calls []ports.ServerCall
	reply ports.ServerReply
	err   error
}

func (u *fakeUpstream) Call(_ context.Context, call ports.ServerCall) (ports.ServerReply, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, call)
	return u.reply, u.err
}

func (u *fakeUpstream) recorded() []ports.ServerCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]ports.ServerCall(nil), u.calls...)
}

type fixture struct {
	svc     *Service
	profile *core.Profile
	skill   *fakeSkill
	keys    *fakeKeys
	up      *fakeUpstream
	clock   *fixedClock
	rnd     *countingRandom
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, profileWith(t, nil))
}

func newFixtureWith(t *testing.T, p *core.Profile) *fixture {
	t.Helper()
	f := &fixture{
		profile: p,
		skill:   &fakeSkill{resp: ports.SkillResponse{Speech: "hello"}},
		keys:    &fakeKeys{set: keySet(t, p, true, true)},
		up:      &fakeUpstream{reply: ports.ServerReply{Status: 200, Body: []byte(`[]`)}},
		clock:   newClock(),
		rnd:     &countingRandom{},
	}
	svc, err := New(Config{Profile: p, Skill: f.skill, Keys: f.keys, Upstream: f.up, Clock: f.clock})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	return f
}

// link is the link a test token carries.
func testLink(t *testing.T, tz string) core.Link {
	t.Helper()
	origin, err := core.ParseOrigin(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	return core.Link{APIKey: testAPIKey, Origin: origin, UserID: "7", TimeZone: tz}
}

func (f *fixture) token(t *testing.T, typ core.TokenType, tz string) string {
	t.Helper()
	tok, err := f.keys.set.Sealer.SealGrant(typ, testLink(t, tz), f.clock.Now(), f.rnd)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// reqOpts describes an Alexa request.
type reqOpts struct {
	typ        string
	intent     string
	locale     string
	token      string
	slots      map[string]any
	timestamp  any // string or number; defaults to the clock's now
	sessionNew bool
}

func (f *fixture) body(t *testing.T, o reqOpts) []byte {
	t.Helper()
	return marshal(t, f.envelope(o))
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// envelope builds the generic JSON form of a request, so a test can break one member.
func (f *fixture) envelope(o reqOpts) map[string]any {
	if o.typ == "" {
		o.typ = "LaunchRequest"
	}
	if o.locale == "" {
		o.locale = "en-US"
	}
	if o.timestamp == nil {
		o.timestamp = f.clock.Now().Format(time.RFC3339)
	}
	user := map[string]any{"userId": "amzn1.ask.account.x"}
	if o.token != "" {
		user["accessToken"] = o.token
	}
	req := map[string]any{"type": o.typ, "requestId": "amzn1.echo-api.request.1", "timestamp": o.timestamp, "locale": o.locale}
	if o.intent != "" {
		in := map[string]any{"name": o.intent}
		if o.slots != nil {
			in["slots"] = o.slots
		}
		req["intent"] = in
	}
	return map[string]any{
		"version": "1.0",
		"session": map[string]any{"new": o.sessionNew, "sessionId": "s1",
			"application": map[string]any{"applicationId": testSkillID}, "user": user},
		"context": map[string]any{"System": map[string]any{
			"application": map[string]any{"applicationId": testSkillID}, "user": user}},
		"request": req,
	}
}

// out is the part of a rendered response the tests read.
type out struct {
	Version  string `json:"version"`
	Response struct {
		OutputSpeech *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"outputSpeech"`
		Card *struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			Content string `json:"content"`
		} `json:"card"`
		Reprompt *struct {
			OutputSpeech struct {
				Text string `json:"text"`
			} `json:"outputSpeech"`
		} `json:"reprompt"`
		ShouldEndSession *bool `json:"shouldEndSession"`
	} `json:"response"`
}

func (f *fixture) handle(t *testing.T, body []byte) out {
	t.Helper()
	raw, err := f.svc.Handle(context.Background(), body)
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	var o out
	if err := json.Unmarshal(raw, &o); err != nil {
		t.Fatalf("response %s: %v", raw, err)
	}
	return o
}

func (o out) speech() string {
	if o.Response.OutputSpeech == nil {
		return ""
	}
	return o.Response.OutputSpeech.Text
}

func (o out) ends() bool { return o.Response.ShouldEndSession != nil && *o.Response.ShouldEndSession }

func (o out) cardType() string {
	if o.Response.Card == nil {
		return ""
	}
	return o.Response.Card.Type
}

var errBoom = errors.New("boom")
