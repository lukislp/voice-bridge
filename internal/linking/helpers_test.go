package linking

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Fixed values of the tests.
const (
	testSkillID     = "amzn1.ask.skill.test-skill-id"
	testClientID    = "voice-bridge-exampleapp"
	testServerID    = "exampleapp-alexa"
	testSecret      = "test-client-secret-1234"
	testAssistState = "assistant-state-1"
	testAddress     = "study.myserver.org"
	testOrigin      = "https://study.myserver.org"
	testAPIKey      = "sk_test_api_key_0001" //nolint:gosec // a test value
	testAssertion   = "assertion-from-the-server-0001"
	testRedirect0   = "https://layla.amazon.com/api/skill/link/VENDOR"
	testRedirect1   = "https://pitangui.amazon.com/api/skill/link/VENDOR"
)

// testVerifier is the assistant's PKCE verifier; testChallenge is its S256 challenge.
var (
	testVerifier  = strings.Repeat("abcde12345", 5)
	testChallenge = core.S256(testVerifier)
)

const baseProfile = `{
  "app_id": "exampleapp",
  "platform": "alexa",
  "display_name": "Example App",
  "skill_id": "` + testSkillID + `",
  "link_host": "voice.example.org",
  "alexa": {
    "client_id": "` + testClientID + `",
    "redirect_uris": ["` + testRedirect0 + `", "` + testRedirect1 + `"],
    "client_auth": "basic"
  },
  "server": {
    "client_id": "` + testServerID + `",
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

// profileWith parses the base profile after mutate changed its generic JSON form.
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

// fixedClock is a clock the test moves by hand.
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

// countingRandom is a deterministic io.Reader: every byte it returns is the next counter
// value. It can be switched to fail.
type countingRandom struct {
	mu   sync.Mutex
	n    byte
	fail bool
}

func (r *countingRandom) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return 0, errors.New("no randomness")
	}
	for i := range p {
		r.n++
		p[i] = r.n
	}
	return len(p), nil
}

func (r *countingRandom) setFail(v bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail = v
}

// fakeKeys returns a fixed KeySet or an error.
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

func (k *fakeKeys) setErr(err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.err = err
}

func fill(b byte) []byte {
	out := make([]byte, core.KeyLen)
	for i := range out {
		out[i] = b
	}
	return out
}

// keySet builds a key set for p's instance. withLink and withToken choose the rings.
func keySet(t *testing.T, p *core.Profile, withLink, withToken, withSecrets bool) ports.KeySet {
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
	set := ports.KeySet{Sealer: sealer}
	if withSecrets {
		if set.ClientSecrets, err = core.NewClientSecrets(map[string][]byte{"k1": []byte(testSecret)}); err != nil {
			t.Fatal(err)
		}
	}
	return set
}

// route is a canned answer of the fake user's server.
type route struct {
	reply ports.ServerReply
	err   error
}

func ok(body string) route { return route{reply: ports.ServerReply{Status: 200, Body: []byte(body)}} }

func status(code int, body string) route {
	return route{reply: ports.ServerReply{Status: code, Body: []byte(body)}}
}

func failure(err error) route { return route{err: err} }

// fakeUpstream answers by "METHOD path", records every call and can block until the context
// of a call ends.
type fakeUpstream struct {
	mu     sync.Mutex
	routes map[string]route
	calls  []ports.ServerCall
	block  bool
}

func newUpstream(routes map[string]route) *fakeUpstream {
	return &fakeUpstream{routes: routes}
}

func (u *fakeUpstream) Call(ctx context.Context, call ports.ServerCall) (ports.ServerReply, error) {
	u.mu.Lock()
	u.calls = append(u.calls, call)
	block := u.block
	r, found := u.routes[call.Method+" "+call.Path]
	u.mu.Unlock()
	if block {
		<-ctx.Done()
		return ports.ServerReply{}, errors.Join(ports.ErrServerUnreachable, ctx.Err())
	}
	if !found {
		return ports.ServerReply{}, ports.ErrServerUnreachable
	}
	return r.reply, r.err
}

func (u *fakeUpstream) set(key string, r route) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.routes[key] = r
}

func (u *fakeUpstream) setBlock(v bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.block = v
}

func (u *fakeUpstream) recorded() []ports.ServerCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]ports.ServerCall(nil), u.calls...)
}

func (u *fakeUpstream) reset() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = nil
}

// Route keys of the fake server.
const (
	routeVersion    = "GET /api/system/version"
	routeClientInfo = "GET /api/auth/oauth-clients/exampleapp-alexa"
	routeExchange   = "POST /api/auth/assertion-exchange"
	routeWhoAmI     = "GET /api/auth/whoami"
)

const (
	versionBody  = `{"version":"1.2.3","timeZone":"Europe/Vienna"}`
	exchangeBody = `{"userId":42,"apiKey":"` + testAPIKey + `"}`
)

func healthyRoutes() map[string]route {
	return map[string]route{
		routeVersion:    ok(versionBody),
		routeClientInfo: ok(`{}`),
		routeExchange:   ok(exchangeBody),
		routeWhoAmI:     ok(`{}`),
	}
}

// fixture is a service with its fakes.
type fixture struct {
	svc     *Service
	profile *core.Profile
	keys    *fakeKeys
	up      *fakeUpstream
	clock   *fixedClock
	rnd     *countingRandom
	// cookie is the browser binding cookie of the last startLinking.
	cookie string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, profileWith(t, nil))
}

func newFixtureWith(t *testing.T, p *core.Profile) *fixture {
	t.Helper()
	f := &fixture{
		profile: p,
		keys:    &fakeKeys{set: keySet(t, p, true, true, true)},
		up:      newUpstream(healthyRoutes()),
		clock:   newClock(),
		rnd:     &countingRandom{},
	}
	svc, err := New(Config{Profile: p, Keys: f.keys, Upstream: f.up, Clock: f.clock, Random: f.rnd})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	return f
}

// authQuery is a valid authorize request.
func authQuery() url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testRedirect0},
		"state":                 {testAssistState},
		"code_challenge":        {testChallenge},
		"code_challenge_method": {"S256"},
	}
}

// ownSource is a form post from the link page itself.
var ownSource = Source{Origin: "https://voice.example.org"}

func submitForm(address string) url.Values {
	q := authQuery()
	q.Set("address", address)
	return q
}

// parseLocation parses a redirect target.
func parseLocation(t *testing.T, loc string) *url.URL {
	t.Helper()
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("location %q: %v", loc, err)
	}
	return u
}

// startLinking runs Submit and returns the sealed link state the server would get back.
func (f *fixture) startLinking(t *testing.T) string {
	t.Helper()
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if res.Kind != Redirect || res.Status != ports.StatusSeeOther {
		t.Fatalf("submit: %+v", res)
	}
	if res.SetBindCookie == "" {
		t.Fatal("submit set no browser binding cookie")
	}
	f.cookie = res.SetBindCookie
	return parseLocation(t, res.Location).Query().Get("state")
}

// callbackQuery is the callback the user's server sends for state.
func callbackQuery(state string) url.Values {
	return url.Values{"state": {state}, "assertion": {testAssertion}}
}

// issueCode runs the linking up to the authorization code.
func (f *fixture) issueCode(t *testing.T) string {
	t.Helper()
	state := f.startLinking(t)
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if res.Kind != Redirect || res.Status != ports.StatusFound {
		t.Fatalf("callback: %+v", res)
	}
	code := parseLocation(t, res.Location).Query().Get("code")
	if code == "" {
		t.Fatalf("no code in %q", res.Location)
	}
	return code
}

func basicRequest(form url.Values) TokenRequest {
	return TokenRequest{Form: form, Basic: true, BasicUser: testClientID, BasicSecret: testSecret}
}

func codeForm(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {testRedirect0},
		"code_verifier": {testVerifier}}
}

func refreshForm(tok string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok}}
}

// issueTokens runs the linking up to the first pair of tokens.
func (f *fixture) issueTokens(t *testing.T) TokenBody {
	t.Helper()
	res := f.svc.Token(context.Background(), basicRequest(codeForm(f.issueCode(t))))
	if res.Status != ports.StatusOK {
		t.Fatalf("token: %+v", res)
	}
	return res.Body
}
