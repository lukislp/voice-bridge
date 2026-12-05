package studyatrium

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// The three intents that used to read whole lists (audit finding S2) ask StudyAtrium for small
// answers with its list limits (?limit=, ?content=false, ?from= and the X-Total-Count header).
// A server before those limits ignores the parameters and sends the whole list; the tests in
// skill_test.go cover that answer, these the new one and the queries.

func TestSmallReplyQueries(t *testing.T) {
	tests := []struct {
		name, intentName, path string
		slots                  map[string]string
		now                    time.Time
		want                   url.Values
	}{
		{"notes overview asks for the count alone", "NotesOverviewIntent", "/api/notes", nil, now,
			url.Values{"limit": {"0"}}},
		{"search asks for the titles of the best five", "SearchNotesIntent", "/api/notes/search",
			map[string]string{"SearchQuery": "Analysis"}, now,
			url.Values{"q": {"Analysis"}, "limit": {"5"}, "content": {"false"}}},
		{"next session asks for one session after now", "NextSessionIntent", "/api/sessions", nil, now,
			url.Values{"from": {"2026-08-30T12:00:01"}, "limit": {"1"}}},
		{"next session rounds a fractional now up to the next second", "NextSessionIntent", "/api/sessions", nil,
			now.Add(500 * time.Millisecond), url.Values{"from": {"2026-08-30T12:00:01"}, "limit": {"1"}}},
		{"next session asks in the server's time zone", "NextSessionIntent", "/api/sessions", nil,
			time.Date(2026, 8, 30, 22, 30, 59, 0, time.UTC), url.Values{"from": {"2026-08-31T00:31:00"}, "limit": {"1"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{tc.path: okTotal(`[]`, "0")})
			req := intent(tc.intentName, "en-US", tc.slots)
			req.Now = tc.now
			run(t, req, server)
			c := server.first()
			if c.method != "GET" || c.path != tc.path || c.query.Encode() != tc.want.Encode() {
				t.Errorf("call %s %s?%s, want %s?%s", c.method, c.path, c.query.Encode(), tc.path, tc.want.Encode())
			}
			if server.callCount() != 1 {
				t.Errorf("%d calls, want one", server.callCount())
			}
		})
	}
}

func TestSmallRepliesUseTheTotal(t *testing.T) {
	tests := []struct {
		name, intentName, locale, path string
		slots                          map[string]string
		reply                          reply
		want                           string
	}{
		{"notes count from the header", "NotesOverviewIntent", "en-US", "/api/notes", nil,
			okTotal(`[]`, "42"), "You have 42 notes in total in StudyAtrium."},
		{"de notes count from the header", "NotesOverviewIntent", "de-DE", "/api/notes", nil,
			okTotal(`[]`, "1"), "Du hast insgesamt 1 Notiz in StudyAtrium."},
		{"no notes", "NotesOverviewIntent", "en-US", "/api/notes", nil,
			okTotal(`[]`, "0"), "You don't have any notes in StudyAtrium right now."},
		{"search counts every hit and reads the titles sent", "SearchNotesIntent", "en-US", "/api/notes/search",
			map[string]string{"SearchQuery": "math"},
			okTotal(`[{"title":"A","content":""},{"title":"B","content":""}]`, "9"),
			"I found 9 notes about math, including: A, B."},
		{"de search", "SearchNotesIntent", "de-DE", "/api/notes/search", map[string]string{"SearchQuery": "Analysis"},
			okTotal(`[{"title":"Ableitungen"}]`, "3"), "Ich habe 3 Notizen zu Analysis gefunden, unter anderem: Ableitungen."},
		{"search without hits", "SearchNotesIntent", "en-US", "/api/notes/search", map[string]string{"SearchQuery": "math"},
			okTotal(`[]`, "0"), "I couldn't find any notes about math."},
		{"search reads at most five titles of a server that ignored the limit", "SearchNotesIntent", "en-US",
			"/api/notes/search", map[string]string{"SearchQuery": "math"},
			ok(`[{"title":"1"},{"title":"2"},{"title":"3"},{"title":"4"},{"title":"5"},{"title":"6"},{"title":"7"}]`),
			"I found 7 notes about math, including: 1, 2, 3, 4, 5."},
		{"next session from a limited answer", "NextSessionIntent", "en-US", "/api/sessions", nil,
			okTotal(`[{"startTime":"2026-09-01T17:15:00","courseName":"Analysis"}]`, "12"),
			"Your next study session is on September 1 at 5:15 PM for Analysis."},
		{"no next session", "NextSessionIntent", "en-US", "/api/sessions", nil,
			okTotal(`[]`, "0"), "You don't have any study session scheduled in StudyAtrium right now."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, intent(tc.intentName, tc.locale, tc.slots), newServer(map[string]reply{tc.path: tc.reply}))
			if !strings.HasPrefix(got.Speech, tc.want+" ") || got.Outcome != ports.OutcomeAnswer {
				t.Errorf("speech = %q (%q), want prefix %q", got.Speech, got.Outcome, tc.want)
			}
		})
	}
}

func TestNotesOverviewWithoutTheHeader(t *testing.T) {
	const counting, plain = "/api/notes?limit=0", "/api/notes?"
	tests := []struct {
		name      string
		replies   map[string]reply
		want      string
		wantCalls []string
	}{
		{
			// A proxy dropped the header of a new server: the empty list is not the count.
			name:      "empty list without the header asks again without parameters",
			replies:   map[string]reply{counting: ok(`[]`), plain: ok(`[{"id":1},{"id":2},{"id":3}]`)},
			want:      "You have 3 notes in total in StudyAtrium.",
			wantCalls: []string{counting, plain},
		},
		{
			name:      "the second answer can be truly empty",
			replies:   map[string]reply{counting: ok(`[]`), plain: ok(`[]`)},
			want:      "You don't have any notes in StudyAtrium right now.",
			wantCalls: []string{counting, plain},
		},
		{
			name:      "the second answer over the size limit is said honestly",
			replies:   map[string]reply{counting: ok(`[]`), plain: tooLarge},
			want:      "Your StudyAtrium server answered, but with more data than I can read out.",
			wantCalls: []string{counting, plain},
		},
		{
			// Only an old server that ignored limit=0 sends notes here: its list is the count.
			name:      "a non-empty list without the header is an old server's whole list",
			replies:   map[string]reply{counting: ok(`[{"id":1},{"id":2}]`)},
			want:      "You have 2 notes in total in StudyAtrium.",
			wantCalls: []string{counting},
		},
		{
			name:      "a header of 0 is believed without a second call",
			replies:   map[string]reply{counting: okTotal(`[]`, "0")},
			want:      "You don't have any notes in StudyAtrium right now.",
			wantCalls: []string{counting},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &fakeServer{byQuery: tc.replies}
			got := run(t, intent("NotesOverviewIntent", "en-US", nil), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			server.mu.Lock()
			calls := make([]string, len(server.calls))
			for i, c := range server.calls {
				calls[i] = c.path + "?" + c.query.Encode()
			}
			server.mu.Unlock()
			if strings.Join(calls, " ") != strings.Join(tc.wantCalls, " ") {
				t.Errorf("calls %v, want %v", calls, tc.wantCalls)
			}
		})
	}
}

func TestSearchWithoutTheHeaderClaimsNoMoreThanItKnows(t *testing.T) {
	five := `[{"title":"1"},{"title":"2"},{"title":"3"},{"title":"4"},{"title":"5"}]`
	for _, tc := range []struct {
		name, locale string
		reply        reply
		want         string
	}{
		{"exactly the limit may be cut: at least", "en-US", ok(five),
			"I found at least 5 notes about math, including: 1, 2, 3, 4, 5."},
		{"de at least", "de-DE", ok(five), "Ich habe mindestens 5 Notizen zu math gefunden, unter anderem: 1, 2, 3, 4, 5."},
		{"fewer than the limit is the whole list", "en-US", ok(`[{"title":"1"},{"title":"2"}]`),
			"I found 2 notes about math, including: 1, 2."},
		{"with the header the total is exact", "en-US", okTotal(five, "5"),
			"I found 5 notes about math, including: 1, 2, 3, 4, 5."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/notes/search": tc.reply})
			got := run(t, intent("SearchNotesIntent", tc.locale, map[string]string{"SearchQuery": "math"}), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			if server.callCount() != 1 {
				t.Errorf("%d calls, want one", server.callCount())
			}
		})
	}
}

func TestABadTotalIsNeverSpoken(t *testing.T) {
	// A count that is not one, or smaller than the list it came with, would make the skill say
	// a wrong number; it answers "not reachable" instead.
	for _, tc := range []struct {
		name, intentName, path string
		slots                  map[string]string
		reply                  reply
	}{
		{"not a number", "NotesOverviewIntent", "/api/notes", nil, okTotal(`[]`, "many")},
		{"negative", "NotesOverviewIntent", "/api/notes", nil, okTotal(`[]`, "-1")},
		{"smaller than the list", "SearchNotesIntent", "/api/notes/search", map[string]string{"SearchQuery": "x"},
			okTotal(`[{"title":"A"},{"title":"B"}]`, "1")},
		{"hits counted but none sent", "SearchNotesIntent", "/api/notes/search", map[string]string{"SearchQuery": "x"},
			okTotal(`[]`, "4")},
		{"next session", "NextSessionIntent", "/api/sessions", nil, okTotal(`[{"startTime":"2026-09-01T17:15:00"}]`, "0")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, intent(tc.intentName, "en-US", tc.slots), newServer(map[string]reply{tc.path: tc.reply}))
			if !strings.HasPrefix(got.Speech, "StudyAtrium couldn't be reached right now.") || got.Outcome != ports.OutcomeUnavailable {
				t.Errorf("speech = %q (%q)", got.Speech, got.Outcome)
			}
		})
	}
}

func TestAListOverTheSizeLimitIsSaidHonestly(t *testing.T) {
	// A server before the list limits sends every note or session; for a large account that is
	// more than the bridge reads (256 KiB). The skill says so instead of "not reachable".
	for _, tc := range []struct {
		intentName, path string
		slots            map[string]string
	}{
		{"NotesOverviewIntent", "/api/notes", nil},
		{"SearchNotesIntent", "/api/notes/search", map[string]string{"SearchQuery": "x"}},
		{"NextSessionIntent", "/api/sessions", nil},
	} {
		t.Run(tc.intentName, func(t *testing.T) {
			got := run(t, intent(tc.intentName, "en-US", tc.slots), newServer(map[string]reply{tc.path: tooLarge}))
			want := "Your StudyAtrium server answered, but with more data than I can read out. " +
				"Updating StudyAtrium to the latest version should fix this. " + followEN
			if got.Speech != want || got.Outcome != ports.OutcomeUnavailable || got.EndSession {
				t.Errorf("got %+v", got)
			}
		})
	}
}
