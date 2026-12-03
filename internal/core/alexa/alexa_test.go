package alexa

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

const skill = "amzn1.ask.skill.test"

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// request builds a request body; the overrides replace parts of the default.
func request(typ, app, sessionApp, ts, extra string) []byte {
	session := ""
	if sessionApp != "-" {
		session = fmt.Sprintf(`"session":{"new":true,"sessionId":"s1","application":{"applicationId":%q},"user":{"userId":"u","accessToken":"session-token"}},`, sessionApp)
	}
	return []byte(fmt.Sprintf(`{"version":"1.0",%s"context":{"System":{"application":{"applicationId":%q},"user":{"userId":"u","accessToken":"ctx-token"},"device":{"deviceId":"d"}},"Viewport":{}},"request":{"type":%q,"requestId":"r","timestamp":%s,"locale":"de-DE"%s}}`,
		session, app, typ, ts, extra))
}

func ts(t time.Time) string { return `"` + t.Format(time.RFC3339) + `"` }

func TestParseAndVerify(t *testing.T) {
	intent := `,"intent":{"name":"CoursesIntent","confirmationStatus":"NONE","slots":{"TimePeriod":{"name":"TimePeriod","value":"heute","resolutions":{"resolutionsPerAuthority":[{"status":{"code":"ER_SUCCESS_NO_MATCH"}},{"status":{"code":"ER_SUCCESS_MATCH"},"values":[{"value":{"id":"today","name":"heute"}}]}]}}}}`
	tests := []struct {
		name string
		body []byte
		at   time.Time
		want error
	}{
		{"launch", request(TypeLaunch, skill, skill, ts(now), ""), now, nil},
		{"intent", request(TypeIntent, skill, skill, ts(now), intent), now, nil},
		{"session ended", request(TypeSessionEnded, skill, skill, ts(now), `,"reason":"USER_INITIATED"`), now, nil},
		{"no session", request(TypeLaunch, skill, "-", ts(now), ""), now, nil},
		{"epoch millis", request(TypeLaunch, skill, skill, fmt.Sprint(now.UnixMilli()), ""), now, nil},
		{"150 s old", request(TypeLaunch, skill, skill, ts(now.Add(-150*time.Second)), ""), now, nil},
		{"151 s old", request(TypeLaunch, skill, skill, ts(now.Add(-151*time.Second)), ""), now, ErrStale},
		{"151 s ahead", request(TypeLaunch, skill, skill, ts(now.Add(151*time.Second)), ""), now, ErrStale},
		{"no timestamp", []byte(`{"version":"1.0","context":{"System":{"application":{"applicationId":"` + skill + `"}}},"request":{"type":"LaunchRequest"}}`), now, ErrStale},
		{"other skill in context", request(TypeLaunch, "amzn1.ask.skill.other", skill, ts(now), ""), now, ErrWrongApplication},
		{"other skill in session", request(TypeLaunch, skill, "amzn1.ask.skill.other", ts(now), ""), now, ErrWrongApplication},
		{"no skill in context", request(TypeLaunch, "", skill, ts(now), ""), now, ErrWrongApplication},
		{"unknown type", request("CanFulfillIntentRequest", skill, skill, ts(now), ""), now, ErrUnknownType},
		{"intent without intent", request(TypeIntent, skill, skill, ts(now), ""), now, ErrMalformed},
		{"version", []byte(strings.Replace(string(request(TypeLaunch, skill, skill, ts(now), "")), `"1.0"`, `"2.0"`, 1)), now, ErrVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := Parse(tt.body)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if err := Verify(e, skill, tt.at); !errors.Is(err, tt.want) {
				t.Errorf("Verify = %v, want %v", err, tt.want)
			}
		})
	}
	if err := Verify(Envelope{Version: Version}, "", now); !errors.Is(err, ErrWrongApplication) {
		t.Errorf("empty skill id: %v", err)
	}
	e, _ := Parse(request(TypeIntent, skill, skill, ts(now), intent))
	if id, name := e.Request.Intent.Slots["TimePeriod"].Resolved(); id != "today" || name != "heute" {
		t.Errorf("Resolved = %q %q", id, name)
	}
	if id, _ := (Slot{}).Resolved(); id != "" {
		t.Error("a slot without resolutions resolved")
	}
	if e.AccessToken() != "ctx-token" || !e.NewSession() {
		t.Error("AccessToken / NewSession")
	}
	e.Context.System.User.AccessToken = ""
	if e.AccessToken() != "session-token" {
		t.Error("the session's token is the fallback")
	}
	e.Session = nil
	if e.AccessToken() != "" || e.NewSession() {
		t.Error("no token without session")
	}
}

func TestParseRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"empty":           "",
		"array":           "[]",
		"trailing":        string(request(TypeLaunch, skill, skill, ts(now), "")) + "{}",
		"trailing brace":  string(request(TypeLaunch, skill, skill, ts(now), "")) + "}",
		"wrong type":      `{"version":1}`,
		"bad timestamp":   string(request(TypeLaunch, skill, skill, `"yesterday"`, "")),
		"bool timestamp":  string(request(TypeLaunch, skill, skill, `true`, "")),
		"slots not a map": string(request(TypeIntent, skill, skill, ts(now), `,"intent":{"name":"X","slots":[]}`)),
	} {
		if _, err := Parse([]byte(body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v, want ErrMalformed", name, err)
		}
	}
	if _, err := Parse(make([]byte, MaxRequestBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
}

func TestRender(t *testing.T) {
	decode := func(b []byte) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m["response"].(map[string]any)
	}
	b, err := Render(Response{Speech: "Hallo <speak>", Reprompt: "Noch was?", Card: &SimpleCard{Title: "T", Content: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	r := decode(b)
	if r["outputSpeech"].(map[string]any)["type"] != "PlainText" || r["outputSpeech"].(map[string]any)["text"] != "Hallo <speak>" {
		t.Errorf("speech %v", r["outputSpeech"])
	}
	if r["reprompt"] == nil || r["shouldEndSession"] != false || r["card"].(map[string]any)["type"] != "Simple" {
		t.Errorf("response %v", r)
	}
	b, _ = Render(Response{Speech: "Bitte verknüpfen", Reprompt: "ignored", LinkAccount: true, EndSession: true, Card: &SimpleCard{Title: "x"}})
	r = decode(b)
	if r["card"].(map[string]any)["type"] != "LinkAccount" || r["reprompt"] != nil || r["shouldEndSession"] != true {
		t.Errorf("link response %v", r)
	}
	b, _ = Render(Response{})
	if r = decode(b); r["outputSpeech"] != nil {
		t.Error("empty speech rendered")
	}
	long := strings.Repeat("ä", maxSpeechChars+10)
	b, _ = Render(Response{Speech: long})
	if got := decode(b)["outputSpeech"].(map[string]any)["text"].(string); len([]rune(got)) != maxSpeechChars {
		t.Errorf("speech not truncated to %d characters: %d", maxSpeechChars, len([]rune(got)))
	}
	if string(RenderEmpty()) != `{"version":"1.0","response":{}}` {
		t.Error("RenderEmpty")
	}
}
