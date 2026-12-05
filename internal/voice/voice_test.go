package voice

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/core/alexa"
	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestNew(t *testing.T) {
	f := newFixture(t)
	full := Config{Profile: f.profile, Skill: f.skill, Keys: f.keys, Upstream: f.up, Clock: f.clock}
	cases := map[string]func(c *Config){
		"profile":  func(c *Config) { c.Profile = nil },
		"skill":    func(c *Config) { c.Skill = nil },
		"keys":     func(c *Config) { c.Keys = nil },
		"upstream": func(c *Config) { c.Upstream = nil },
		"clock":    func(c *Config) { c.Clock = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := full
			mutate(&c)
			if _, err := New(c); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	t.Run("unknown default time zone", func(t *testing.T) {
		c := full
		c.Profile = profileWith(t, func(m map[string]any) { m["default_time_zone"] = "Mars/Olympus" })
		if _, err := New(c); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestRejectedRequests(t *testing.T) {
	f := newFixture(t)
	now := f.clock.Now()
	stamp := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	cases := []struct {
		name string
		body func() []byte
		want error // an error of the core that must be wrapped as well, or nil
	}{
		{"malformed json", func() []byte { return []byte(`{"version":`) }, alexa.ErrMalformed},
		{"not an object", func() []byte { return []byte(`[]`) }, alexa.ErrMalformed},
		{"empty", func() []byte { return nil }, alexa.ErrMalformed},
		{"trailing data", func() []byte { return append(f.body(t, reqOpts{}), []byte(` {}`)...) }, alexa.ErrMalformed},
		{"too large", func() []byte { return bytes.Repeat([]byte(" "), alexa.MaxRequestBytes+1) }, alexa.ErrTooLarge},
		{"wrong application in the context", func() []byte {
			e := f.envelope(reqOpts{})
			e["context"].(map[string]any)["System"].(map[string]any)["application"] = map[string]any{"applicationId": "amzn1.ask.skill.other"}
			return marshal(t, e)
		}, alexa.ErrWrongApplication},
		{"wrong application in the session", func() []byte {
			e := f.envelope(reqOpts{})
			e["session"].(map[string]any)["application"] = map[string]any{"applicationId": "amzn1.ask.skill.other"}
			return marshal(t, e)
		}, alexa.ErrWrongApplication},
		{"no application at all", func() []byte {
			e := f.envelope(reqOpts{})
			e["context"].(map[string]any)["System"].(map[string]any)["application"] = map[string]any{}
			return marshal(t, e)
		}, alexa.ErrWrongApplication},
		{"version 2.0", func() []byte {
			e := f.envelope(reqOpts{})
			e["version"] = "2.0"
			return marshal(t, e)
		}, alexa.ErrVersion},
		{"timestamp 151 s old", func() []byte { return f.body(t, reqOpts{timestamp: stamp(-151 * time.Second)}) }, alexa.ErrStale},
		{"timestamp 151 s in the future", func() []byte { return f.body(t, reqOpts{timestamp: stamp(151 * time.Second)}) }, alexa.ErrStale},
		{"timestamp missing", func() []byte {
			e := f.envelope(reqOpts{})
			delete(e["request"].(map[string]any), "timestamp")
			return marshal(t, e)
		}, alexa.ErrStale},
		{"timestamp not a time", func() []byte { return f.body(t, reqOpts{timestamp: "yesterday"}) }, alexa.ErrMalformed},
		{"unknown request type", func() []byte { return f.body(t, reqOpts{typ: "AudioPlayer.PlaybackStarted"}) }, alexa.ErrUnknownType},
		{"intent request without an intent", func() []byte { return f.body(t, reqOpts{typ: alexa.TypeIntent}) }, alexa.ErrMalformed},
		{"intent request with an empty intent name", func() []byte {
			e := f.envelope(reqOpts{typ: alexa.TypeIntent, intent: "X"})
			e["request"].(map[string]any)["intent"] = map[string]any{"name": ""}
			return marshal(t, e)
		}, alexa.ErrMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := f.svc.Handle(context.Background(), tc.body())
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("err = %v, want ErrRejected", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("err = %v does not wrap %v", err, tc.want)
			}
			if resp != nil {
				t.Errorf("a rejected request got a response: %s", resp)
			}
			if f.skill.calls() != 0 {
				t.Error("the skill ran for a rejected request")
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("the upstream was called %d times", n)
			}
		})
	}
}

func TestTimestampToleranceBoundary(t *testing.T) {
	f := newFixture(t)
	tok := f.token(t, core.TypeAccess, "")
	for _, d := range []time.Duration{-150 * time.Second, 150 * time.Second} {
		stamp := f.clock.Now().Add(d).Format(time.RFC3339)
		o := f.handle(t, f.body(t, reqOpts{token: tok, timestamp: stamp}))
		if o.speech() != "hello" {
			t.Errorf("%v: speech = %q", d, o.speech())
		}
	}
	// Epoch milliseconds are accepted as well.
	ms := f.clock.Now().UnixMilli()
	if o := f.handle(t, f.body(t, reqOpts{token: tok, timestamp: ms})); o.speech() != "hello" {
		t.Errorf("epoch ms: speech = %q", o.speech())
	}
}

func TestSessionEndedAndExceptionGetAnEmptyResponse(t *testing.T) {
	for _, typ := range []string{alexa.TypeSessionEnded, alexa.TypeException} {
		t.Run(typ, func(t *testing.T) {
			f := newFixture(t)
			raw, err := f.svc.Handle(context.Background(), f.body(t, reqOpts{typ: typ}))
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != `{"version":"1.0","response":{}}` {
				t.Errorf("response = %s", raw)
			}
			if f.skill.calls() != 0 {
				t.Error("the skill ran")
			}
		})
	}
}

func TestLinkRequired(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fixture) string // returns the token to send
	}{
		{"no token", func(*fixture) string { return "" }},
		{"garbage token", func(*fixture) string { return "vb1.a.k1.AAAA" }},
		{"not a token", func(*fixture) string { return "hello" }},
		{"tampered token", func(f *fixture) string {
			tok := f.token(t, core.TypeAccess, "")
			b := []byte(tok)
			b[len(b)-5] ^= 1
			return string(b)
		}},
		{"expired token", func(f *fixture) string {
			tok := f.token(t, core.TypeAccess, "")
			f.clock.Advance(core.AccessLifetime + time.Second)
			return tok
		}},
		{"refresh token in place of an access token", func(f *fixture) string { return f.token(t, core.TypeRefresh, "") }},
		{"token of another instance", func(f *fixture) string {
			other := profileWith(t, func(m map[string]any) { m["skill_id"] = "amzn1.ask.skill.other" })
			tok, err := keySet(t, other, true, true).Sealer.SealGrant(core.TypeAccess, testLink(t, ""), f.clock.Now(), f.rnd)
			if err != nil {
				t.Fatal(err)
			}
			return tok
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tok := tc.setup(f)
			o := f.handle(t, f.body(t, reqOpts{typ: alexa.TypeIntent, intent: "CoursesIntent", token: tok, locale: "de-DE"}))
			if o.cardType() != "LinkAccount" || !o.ends() {
				t.Fatalf("response = %+v", o.Response)
			}
			if want := "notice:de-DE:" + string(ports.NoticeLinkRequired); o.speech() != want {
				t.Errorf("speech = %q, want %q", o.speech(), want)
			}
			if f.skill.calls() != 0 {
				t.Error("the skill ran without a valid link")
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("upstream calls = %d", n)
			}
		})
	}
}

func TestLinkRequiredWhenTheProfileNowDeniesTheServer(t *testing.T) {
	f := newFixture(t)
	tok := f.token(t, core.TypeAccess, "")
	denied := profileWith(t, func(m map[string]any) {
		m["server"].(map[string]any)["hosts"] = map[string]any{"allow": []string{}, "deny": []string{"myserver.org"}}
	})
	f2 := newFixtureWith(t, denied)
	f2.keys.set = f.keys.set
	o := f2.handle(t, f2.body(t, reqOpts{token: tok}))
	if o.cardType() != "LinkAccount" || f2.skill.calls() != 0 {
		t.Fatalf("response = %+v", o.Response)
	}
}

func TestKeysUnavailable(t *testing.T) {
	cases := map[string]func(f *fixture){
		"keys error": func(f *fixture) { f.keys.err = ports.ErrKeysUnavailable },
		"no token ring": func(f *fixture) {
			f.keys.set = keySet(t, f.profile, true, false)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tok := f.token(t, core.TypeAccess, "")
			setup(f)
			o := f.handle(t, f.body(t, reqOpts{token: tok, locale: "en-GB"}))
			if want := "notice:en-GB:" + string(ports.NoticeUnavailable); o.speech() != want {
				t.Errorf("speech = %q, want %q", o.speech(), want)
			}
			if o.cardType() != "" {
				t.Errorf("an outage must not ask the user to link again: card %q", o.cardType())
			}
			if !o.ends() || f.skill.calls() != 0 {
				t.Errorf("ends = %v, skill calls = %d", o.ends(), f.skill.calls())
			}
		})
	}
}

func TestLinkFreeIntentsRunWithoutALink(t *testing.T) {
	cases := map[string]func(f *fixture) string{
		"no token":      func(*fixture) string { return "" },
		"invalid token": func(*fixture) string { return "hello" },
		"keys error":    func(f *fixture) string { f.keys.err = ports.ErrKeysUnavailable; return "" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.skill.linkFree = map[string]bool{"AMAZON.HelpIntent": true}
			f.skill.resp = ports.SkillResponse{Speech: "help", Reprompt: "what?"}
			// A link-free intent that reaches for the server anyway gets nothing from it.
			var callErr error
			f.skill.run = func(ctx context.Context, server ports.ServerClient) {
				_, callErr = server.Get(ctx, "/api/courses", nil)
			}
			tok := setup(f)
			o := f.handle(t, f.body(t, reqOpts{typ: alexa.TypeIntent, intent: "AMAZON.HelpIntent", token: tok, locale: "en-GB"}))
			if o.speech() != "help" || o.ends() || o.cardType() != "" {
				t.Fatalf("response = %+v", o.Response)
			}
			req := f.skill.last(t)
			if req.Linked || req.Intent != "AMAZON.HelpIntent" || req.Locale != "en-GB" {
				t.Errorf("request = %+v", req)
			}
			if req.Location == nil || req.Location.String() != "Europe/Berlin" {
				t.Errorf("location = %v, want the profile's default", req.Location)
			}
			if !errors.Is(callErr, ports.ErrServerUnreachable) {
				t.Errorf("server call err = %v, want unreachable", callErr)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("upstream calls = %d", n)
			}
		})
	}
}

func TestLinkFreeIntentWithALinkIsLinked(t *testing.T) {
	f := newFixture(t)
	f.skill.linkFree = map[string]bool{"AMAZON.HelpIntent": true}
	f.handle(t, f.body(t, reqOpts{typ: alexa.TypeIntent, intent: "AMAZON.HelpIntent", token: f.token(t, core.TypeAccess, "Asia/Tokyo")}))
	if req := f.skill.last(t); !req.Linked || req.Location.String() != "Asia/Tokyo" {
		t.Errorf("request = %+v", req)
	}
}

func TestLaunchAndDataIntentsStillNeedALink(t *testing.T) {
	for _, opts := range []reqOpts{{typ: alexa.TypeLaunch}, {typ: alexa.TypeIntent, intent: "CoursesIntent"}} {
		f := newFixture(t)
		// Even an intent the skill lists does not make a launch link-free.
		f.skill.linkFree = map[string]bool{"AMAZON.HelpIntent": true, "": true}
		o := f.handle(t, f.body(t, opts))
		if o.cardType() != "LinkAccount" || f.skill.calls() != 0 {
			t.Errorf("%+v: response = %+v", opts, o.Response)
		}
	}
}

func TestLocaleResolution(t *testing.T) {
	cases := []struct{ requested, want string }{
		{"en-US", "en-US"},
		{"en-GB", "en-GB"},
		{"de-DE", "de-DE"},
		{"EN-gb", "en-GB"},
		{"en-AU", "en-US"}, // the first supported English locale
		{"en", "en-US"},
		{"de-AT", "de-DE"},
		{"fr-FR", "en-US"}, // the fallback
		{"", "en-US"},
		{"not a locale", "en-US"},
	}
	for _, tc := range cases {
		t.Run(tc.requested, func(t *testing.T) {
			f := newFixture(t)
			e := f.envelope(reqOpts{token: f.token(t, core.TypeAccess, "")})
			e["request"].(map[string]any)["locale"] = tc.requested
			f.handle(t, marshal(t, e))
			if got := f.skill.last(t).Locale; got != tc.want {
				t.Errorf("locale = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTimeZone(t *testing.T) {
	cases := []struct{ name, tz, want string }{
		{"from the token", "Asia/Tokyo", "Asia/Tokyo"},
		{"none in the token", "", "Europe/Berlin"},
		{"unknown name", "Mars/Olympus", "Europe/Berlin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, tc.tz)}))
			req := f.skill.last(t)
			if req.Location == nil || req.Location.String() != tc.want {
				t.Errorf("location = %v, want %s", req.Location, tc.want)
			}
			if !req.Now.Equal(f.clock.Now()) {
				t.Errorf("now = %v, want the clock's %v", req.Now, f.clock.Now())
			}
		})
	}
}

func TestSkillRequestKinds(t *testing.T) {
	t.Run("launch", func(t *testing.T) {
		f := newFixture(t)
		f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, ""), sessionNew: true}))
		req := f.skill.last(t)
		if req.Kind != ports.KindLaunch || req.Intent != "" || req.Slots != nil || !req.NewSession {
			t.Errorf("req = %+v", req)
		}
	})
	t.Run("intent in a running session", func(t *testing.T) {
		f := newFixture(t)
		f.handle(t, f.body(t, reqOpts{typ: alexa.TypeIntent, intent: "CoursesIntent", token: f.token(t, core.TypeAccess, "")}))
		req := f.skill.last(t)
		if req.Kind != ports.KindIntent || req.Intent != "CoursesIntent" || req.NewSession || len(req.Slots) != 0 {
			t.Errorf("req = %+v", req)
		}
	})
	t.Run("token in the session only", func(t *testing.T) {
		f := newFixture(t)
		e := f.envelope(reqOpts{token: f.token(t, core.TypeAccess, "")})
		delete(e["context"].(map[string]any)["System"].(map[string]any), "user")
		if o := f.handle(t, marshal(t, e)); o.speech() != "hello" {
			t.Errorf("speech = %q", o.speech())
		}
	})
	t.Run("no session object", func(t *testing.T) {
		f := newFixture(t)
		e := f.envelope(reqOpts{token: f.token(t, core.TypeAccess, "")})
		delete(e, "session")
		if o := f.handle(t, marshal(t, e)); o.speech() != "hello" {
			t.Errorf("speech = %q", o.speech())
		}
		if f.skill.last(t).NewSession {
			t.Error("without a session object the request opens none")
		}
	})
}

func TestSlots(t *testing.T) {
	f := newFixture(t)
	slots := map[string]any{
		"course": map[string]any{
			"name": "course", "value": "maths",
			"resolutions": map[string]any{"resolutionsPerAuthority": []any{
				map[string]any{"status": map[string]any{"code": "ER_SUCCESS_NO_MATCH"}},
				map[string]any{
					"status": map[string]any{"code": "ER_SUCCESS_MATCH"},
					"values": []any{map[string]any{"value": map[string]any{"id": "c-17", "name": "Mathematics"}}},
				},
			}},
		},
		"plain": map[string]any{"name": "plain", "value": "hello"},
		"nomatch": map[string]any{
			"name": "nomatch", "value": "zzz",
			"resolutions": map[string]any{"resolutionsPerAuthority": []any{
				map[string]any{"status": map[string]any{"code": "ER_SUCCESS_NO_MATCH"}},
			}},
		},
		"empty": map[string]any{"name": "empty"},
	}
	f.handle(t, f.body(t, reqOpts{typ: alexa.TypeIntent, intent: "NotesIntent", slots: slots, token: f.token(t, core.TypeAccess, "")}))
	got := f.skill.last(t).Slots
	want := map[string]ports.Slot{
		"course":  {Value: "maths", ResolvedID: "c-17", ResolvedName: "Mathematics"},
		"plain":   {Value: "hello"},
		"nomatch": {Value: "zzz"},
		"empty":   {},
	}
	if len(got) != len(want) {
		t.Fatalf("slots = %+v", got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("slot %s = %+v, want %+v", k, got[k], w)
		}
	}
	if v := f.skill.last(t).SlotValue("course"); v != "maths" {
		t.Errorf("SlotValue = %q", v)
	}
}

func TestSkillAnswerIsRendered(t *testing.T) {
	f := newFixture(t)
	f.skill.resp = ports.SkillResponse{Speech: "Three courses.", Reprompt: "Anything else?",
		Card: &ports.Card{Title: "Courses", Content: "3"}}
	o := f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
	if o.speech() != "Three courses." || o.Response.OutputSpeech.Type != "PlainText" {
		t.Errorf("speech = %+v", o.Response.OutputSpeech)
	}
	if o.Response.Reprompt == nil || o.Response.Reprompt.OutputSpeech.Text != "Anything else?" || o.ends() {
		t.Errorf("reprompt/end = %+v / %v", o.Response.Reprompt, o.ends())
	}
	if o.cardType() != "Simple" || o.Response.Card.Title != "Courses" || o.Response.Card.Content != "3" {
		t.Errorf("card = %+v", o.Response.Card)
	}
	if o.Version != "1.0" {
		t.Errorf("version = %q", o.Version)
	}
}

func TestOutcomeLinkRequiredEndsTheSessionWithTheLinkCard(t *testing.T) {
	f := newFixture(t)
	f.skill.resp = ports.SkillResponse{Speech: "Please link again.", Reprompt: "still there?",
		Card: &ports.Card{Title: "x", Content: "y"}, Outcome: ports.OutcomeLinkRequired}
	o := f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
	if o.cardType() != "LinkAccount" || !o.ends() || o.Response.Reprompt != nil {
		t.Fatalf("response = %+v", o.Response)
	}
	if o.speech() != "Please link again." {
		t.Errorf("speech = %q", o.speech())
	}
}

func TestOtherOutcomesKeepTheSkillsAnswer(t *testing.T) {
	for _, oc := range []ports.Outcome{ports.OutcomePermissionMissing, ports.OutcomeUnavailable} {
		f := newFixture(t)
		f.skill.resp = ports.SkillResponse{Speech: "nope", Reprompt: "retry?", Outcome: oc}
		o := f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
		if o.cardType() != "" || o.ends() || o.speech() != "nope" || o.Response.Reprompt == nil {
			t.Errorf("%s: response = %+v", oc, o.Response)
		}
	}
}

func TestSkillFailures(t *testing.T) {
	cases := map[string]func(s *fakeSkill){
		"error":        func(s *fakeSkill) { s.err = errBoom },
		"panic string": func(s *fakeSkill) { s.panicVal = "kaboom" },
		"panic error":  func(s *fakeSkill) { s.panicVal = errBoom },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			setup(f.skill)
			o := f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, ""), locale: "de-DE"}))
			if want := "notice:de-DE:" + string(ports.NoticeUnavailable); o.speech() != want {
				t.Errorf("speech = %q, want %q", o.speech(), want)
			}
			if o.cardType() != "" || !o.ends() {
				t.Errorf("response = %+v", o.Response)
			}
			if strings.Contains(o.speech(), "kaboom") {
				t.Error("a panic message must not reach the user")
			}
		})
	}
}

func TestSkillGetsARequestBudget(t *testing.T) {
	f := newFixture(t)
	f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
	f.skill.mu.Lock()
	ctx := f.skill.ctxs[0]
	f.skill.mu.Unlock()
	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatal("the skill's context has no deadline")
	}
	if left := time.Until(dl); left <= 0 || left > 6*time.Second {
		t.Errorf("budget left = %v, want at most 6 s", left)
	}
}

func TestBoundServerClient(t *testing.T) {
	t.Run("get adds origin, key, header and limits", func(t *testing.T) {
		f := newFixture(t)
		f.skill.run = func(ctx context.Context, s ports.ServerClient) {
			rep, err := s.Get(ctx, "/api/courses", url.Values{"limit": {"5"}})
			if err != nil || rep.Status != 200 {
				t.Errorf("get: %+v, %v", rep, err)
			}
		}
		f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
		calls := f.up.recorded()
		if len(calls) != 1 {
			t.Fatalf("calls = %+v", calls)
		}
		c := calls[0]
		if c.Method != ports.MethodGet || c.Origin.String() != testOrigin || c.Path != "/api/courses" ||
			c.Query.Get("limit") != "5" || c.APIKeyHeader != "X-Api-Key" || c.APIKey != testAPIKey ||
			c.Body != nil || c.MaxResponseBytes != 256<<10 || c.Timeout != 3*time.Second {
			t.Errorf("call = %+v", c)
		}
	})
	t.Run("post sends the body", func(t *testing.T) {
		f := newFixture(t)
		f.skill.run = func(ctx context.Context, s ports.ServerClient) {
			if _, err := s.Post(ctx, "/api/notes", []byte(`{"a":1}`)); err != nil {
				t.Errorf("post: %v", err)
			}
			if _, err := s.Post(ctx, "/api/notes", bytes.Repeat([]byte("x"), 16<<10)); err != nil {
				t.Errorf("a body of exactly 16 KiB is allowed: %v", err)
			}
		}
		f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
		calls := f.up.recorded()
		if len(calls) != 2 || calls[0].Method != ports.MethodPost || string(calls[0].Body) != `{"a":1}` ||
			calls[0].APIKey != testAPIKey || calls[0].Query != nil {
			t.Fatalf("calls = %+v", calls)
		}
	})
	t.Run("invalid paths and oversize bodies are refused before the upstream", func(t *testing.T) {
		f := newFixture(t)
		f.skill.run = func(ctx context.Context, s ports.ServerClient) {
			for _, p := range []string{"", "api", "/a/../b", "/a//b", "/a b", "/a?x=1", "/a#x", "/" + strings.Repeat("a", 256), "http://evil.example.org/"} {
				if _, err := s.Get(ctx, p, nil); !errors.Is(err, ErrBadPath) {
					t.Errorf("get %q: err = %v, want ErrBadPath", p, err)
				}
				if _, err := s.Post(ctx, p, []byte(`{}`)); !errors.Is(err, ErrBadPath) {
					t.Errorf("post %q: err = %v, want ErrBadPath", p, err)
				}
			}
			if _, err := s.Post(ctx, "/api/notes", bytes.Repeat([]byte("x"), 16<<10+1)); !errors.Is(err, ErrBodyTooLarge) {
				t.Errorf("oversize body: err = %v", err)
			}
		}
		f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
		if n := len(f.up.recorded()); n != 0 {
			t.Errorf("the upstream was called %d times", n)
		}
	})
	t.Run("upstream errors and statuses reach the skill unchanged", func(t *testing.T) {
		f := newFixture(t)
		f.up.reply = ports.ServerReply{Status: 401}
		var gotStatus int
		var gotErr error
		f.skill.run = func(ctx context.Context, s ports.ServerClient) {
			rep, _ := s.Get(ctx, "/api/courses", nil)
			gotStatus = rep.Status
			f.up.mu.Lock()
			f.up.err = ports.ErrServerUnreachable
			f.up.mu.Unlock()
			_, gotErr = s.Get(ctx, "/api/courses", nil)
		}
		f.handle(t, f.body(t, reqOpts{token: f.token(t, core.TypeAccess, "")}))
		if gotStatus != ports.StatusUnauthorized || !errors.Is(gotErr, ports.ErrServerUnreachable) {
			t.Errorf("status = %d, err = %v", gotStatus, gotErr)
		}
	})
}
