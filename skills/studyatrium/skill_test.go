package studyatrium

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestBuiltInsAndStaticIntents(t *testing.T) {
	tests := []struct {
		name   string
		req    ports.SkillRequest
		speech string
		end    bool
		reask  bool // reprompt equals the speech
		follow string
	}{
		{"launch de", ports.SkillRequest{Kind: ports.KindLaunch, Locale: "de-DE"},
			"Willkommen bei Study Atrium. Sag zum Testen einfach: sag hallo.", false, true, ""},
		{"launch en-GB", ports.SkillRequest{Kind: ports.KindLaunch, Locale: "en-GB"},
			"Welcome to Study Atrium. To test the connection, just say: say hello.", false, true, ""},
		{"test de", intent("TestIntent", "de-DE", nil),
			answerOf("Verbindung funktioniert. Study Atrium ist bereit.", followDE), false, false, followDE},
		{"test en-US", intent("TestIntent", "en-US", nil),
			answerOf("Connection is working. Study Atrium is ready.", followEN), false, false, followEN},
		{"help en", intent("AMAZON.HelpIntent", "en-US", nil),
			"You can ask me things like: how many courses do I have, is my focus timer running, " +
				"how long have I studied today, what are my study goals, or create a note.", false, true, ""},
		{"fallback de", intent("AMAZON.FallbackIntent", "de-DE", nil),
			"Das habe ich nicht verstanden. Sag zum Beispiel: wie viele Kurse habe ich.", false, true, ""},
		{"unknown intent answers like fallback", intent("SomethingElseIntent", "en-US", nil),
			"I didn't get that. Try saying: how many courses do I have.", false, true, ""},
		{"unknown kind answers like fallback", ports.SkillRequest{Kind: "other", Locale: "en-US"},
			"I didn't get that. Try saying: how many courses do I have.", false, true, ""},
		{"navigate home de", intent("AMAZON.NavigateHomeIntent", "de-DE", nil),
			"Du bist bereits bei Study Atrium. Frag mich einfach etwas, zum Beispiel wie viele Kurse du hast.",
			false, true, ""},
		{"navigate home en", intent("AMAZON.NavigateHomeIntent", "en-GB", nil),
			"You're already at Study Atrium. Just ask me something, like how many courses you have.", false, true, ""},
		{"stop de", intent("AMAZON.StopIntent", "de-DE", nil), "Bis bald.", true, false, ""},
		{"cancel en", intent("AMAZON.CancelIntent", "en-US", nil), "See you soon.", true, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(nil)
			got := run(t, tc.req, server)
			if got.Speech != tc.speech {
				t.Errorf("speech = %q, want %q", got.Speech, tc.speech)
			}
			if got.EndSession != tc.end {
				t.Errorf("EndSession = %v, want %v", got.EndSession, tc.end)
			}
			switch {
			case tc.end:
				if got.Reprompt != "" {
					t.Errorf("a closing answer has reprompt %q", got.Reprompt)
				}
			case tc.reask:
				if got.Reprompt != tc.speech {
					t.Errorf("reprompt = %q, want the speech", got.Reprompt)
				}
			default:
				if got.Reprompt != tc.follow {
					t.Errorf("reprompt = %q, want %q", got.Reprompt, tc.follow)
				}
			}
			if got.Outcome != ports.OutcomeAnswer {
				t.Errorf("outcome = %q", got.Outcome)
			}
			if n := server.callCount(); n != 0 {
				t.Errorf("%d server calls, want none", n)
			}
		})
	}
}

func TestNilLocationDefaultsToUTC(t *testing.T) {
	// 2026-08-30T10:30:00 naive read in UTC is 30 minutes ago at now = 11:00 UTC.
	req := intent("StudyTimeIntent", "en-US", map[string]string{"TimePeriod": "today"})
	req.Location = nil
	req.Now = time.Date(2026, 8, 30, 11, 0, 0, 0, time.UTC)
	server := newServer(map[string]reply{"/api/sessions/history": ok(
		`[{"startTime":"2026-08-30T10:00:00","endTime":"2026-08-30T10:30:00"}]`)})
	got := run(t, req, server)
	if want := answerOf("You've studied 30 minutes today.", followEN); got.Speech != want {
		t.Errorf("speech = %q, want %q", got.Speech, want)
	}
}

func TestCourses(t *testing.T) {
	tests := []struct {
		name, locale, body, want string
	}{
		{"de plural", "de-DE", `[{"id":1},{"id":2}]`, "Du hast aktuell 2 Kurse in StudyAtrium."},
		{"de singular", "de-DE", `[{"id":1}]`, "Du hast aktuell 1 Kurs in StudyAtrium."},
		{"de none", "de-DE", `[]`, "Du hast aktuell keine Kurse in StudyAtrium angelegt."},
		{"null is none", "de-DE", `null`, "Du hast aktuell keine Kurse in StudyAtrium angelegt."},
		{"en plural", "en-US", `[{"id":1},{"id":2}]`, "You currently have 2 courses in StudyAtrium."},
		{"en singular", "en-GB", `[{"id":1}]`, "You currently have 1 course in StudyAtrium."},
		{"en none", "en-US", `[]`, "You don't have any courses set up in StudyAtrium yet."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/courses": ok(tc.body)})
			got := run(t, intent("CoursesIntent", tc.locale, nil), server)
			follow := followEN
			if strings.HasPrefix(tc.locale, "de") {
				follow = followDE
			}
			if want := answerOf(tc.want, follow); got.Speech != want {
				t.Errorf("speech = %q, want %q", got.Speech, want)
			}
			if got.Reprompt != follow || got.EndSession || got.Outcome != ports.OutcomeAnswer {
				t.Errorf("session not kept open as an answer: %+v", got)
			}
			if c := server.first(); c.method != "GET" || c.path != "/api/courses" || len(c.query) != 0 {
				t.Errorf("call = %+v", c)
			}
		})
	}
}

func TestTimerStatus(t *testing.T) {
	tests := []struct {
		name, locale, body, want string
	}{
		{"not running", "de-DE", `{"isRunning":false}`, "Gerade läuft kein Fokus-Timer."},
		{"missing flag", "de-DE", `{}`, "Gerade läuft kein Fokus-Timer."},
		{"break", "de-DE", `{"isRunning":true,"isBreak":true}`, "Dein Fokus-Timer läuft, du bist gerade in einer Pause."},
		{"focused", "de-DE", `{"isRunning":true,"isBreak":false}`, "Dein Fokus-Timer läuft gerade."},
		{"en focused", "en-US", `{"isRunning":true}`, "Your focus timer is running right now."},
		{"en break", "en-GB", `{"isRunning":true,"isBreak":true}`, "Your focus timer is running, you're currently on a break."},
		{"en not running", "en-US", `{"isRunning":false}`, "Your focus timer isn't running right now."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/timerstate": ok(tc.body)})
			got := run(t, intent("TimerStatusIntent", tc.locale, nil), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
		})
	}
}

func TestStudyTime(t *testing.T) {
	two := func(d time.Duration) string { return naive(now.Add(-d)) }
	tests := []struct {
		name     string
		slot     ports.Slot
		locale   string
		body     string
		wantDays string
		want     string
	}{
		{"today under an hour", ports.Slot{Value: "heute"}, "de-DE",
			`[{"startTime":"` + two(2*time.Hour) + `","endTime":"` + two(2*time.Hour-45*time.Minute) + `"}]`,
			"1", "Du hast heute 45 Minuten gelernt."},
		{"in-progress session counts elapsed time only", ports.Slot{Value: "heute"}, "de-DE",
			`[{"startTime":"` + two(2*time.Hour) + `","endTime":"` + naive(now.Add(3*time.Hour)) + `"}]`,
			"1", "Du hast heute 2 Stunden gelernt."},
		{"this week over an hour", ports.Slot{Value: "diese Woche"}, "de-DE",
			`[{"startTime":"` + naive(now.AddDate(0, 0, -2)) + `","endTime":"` + naive(now.AddDate(0, 0, -2).Add(90*time.Minute)) + `"},` +
				`{"startTime":"` + naive(now.AddDate(0, 0, -3)) + `","endTime":"` + naive(now.AddDate(0, 0, -3).Add(60*time.Minute)) + `"}]`,
			"7", "Du hast diese Woche 2 Stunden und 30 Minuten gelernt."},
		{"last week excludes this week", ports.Slot{Value: "letzte Woche"}, "de-DE",
			`[{"startTime":"` + naive(now.AddDate(0, 0, -2)) + `","endTime":"` + naive(now.AddDate(0, 0, -2).Add(5*time.Hour)) + `"},` +
				`{"startTime":"` + naive(now.AddDate(0, 0, -10)) + `","endTime":"` + naive(now.AddDate(0, 0, -10).Add(30*time.Minute)) + `"}]`,
			"14", "Du hast letzte Woche 30 Minuten gelernt."},
		{"this month nothing", ports.Slot{Value: "diesen Monat"}, "de-DE", `[]`,
			"30", "Du hast diesen Monat noch nicht gelernt."},
		{"last month", ports.Slot{Value: "letzten Monat"}, "de-DE",
			`[{"startTime":"` + naive(now.AddDate(0, 0, -40)) + `","endTime":"` + naive(now.AddDate(0, 0, -40).Add(time.Hour)) + `"}]`,
			"60", "Du hast letzten Monat 1 Stunde gelernt."},
		{"en last week", ports.Slot{Value: "last week"}, "en-US",
			`[{"startTime":"` + naive(now.AddDate(0, 0, -2)) + `","endTime":"` + naive(now.AddDate(0, 0, -2).Add(time.Hour)) + `"},` +
				`{"startTime":"` + naive(now.AddDate(0, 0, -10)) + `","endTime":"` + naive(now.AddDate(0, 0, -10).Add(2*time.Hour)) + `"}]`,
			"14", "You've studied 2 hours last week."},
		{"resolved id wins over the spoken value", ports.Slot{Value: "heute", ResolvedID: "last_month"}, "de-DE", `[]`,
			"60", "Du hast letzten Monat noch nicht gelernt."},
		{"unknown resolved id falls back to the value", ports.Slot{Value: "this month", ResolvedID: "bogus"}, "en-GB", `[]`,
			"30", "You haven't studied this month yet."},
		{"no slot means today", ports.Slot{}, "en-US", `[]`, "1", "You haven't studied today yet."},
		{"unknown phrase means today", ports.Slot{Value: "gestern"}, "de-DE", `[]`, "1", "Du hast heute noch nicht gelernt."},
		{"sessions without usable times are skipped", ports.Slot{Value: "heute"}, "de-DE",
			`[{"startTime":"junk","endTime":"` + two(time.Hour) + `"},{"startTime":"` + two(2*time.Hour) + `"},{"startTime":7},"x"]`,
			"1", "Du hast heute noch nicht gelernt."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/sessions/history": ok(tc.body)})
			req := intent("StudyTimeIntent", tc.locale, nil)
			req.Slots = map[string]ports.Slot{"TimePeriod": tc.slot}
			got := run(t, req, server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			c := server.first()
			if c.query.Get("days") != tc.wantDays || c.query.Get("onlyCompleted") != "false" {
				t.Errorf("query = %v, want days=%s onlyCompleted=false", c.query, tc.wantDays)
			}
		})
	}
}

func TestStudyTimeUsesTheServersTimeZone(t *testing.T) {
	// 2026-08-31 03:00 UTC is 23:00 on Aug 30 in New York and 05:00 on Aug 31 in Berlin. A
	// session at the naive local time 04:00-05:00 on Aug 30 is 19 hours back in New York, but 25
	// hours back (outside "today") in Berlin.
	at := time.Date(2026, 8, 31, 3, 0, 0, 0, time.UTC)
	body := `[{"startTime":"2026-08-30T04:00:00","endTime":"2026-08-30T05:00:00"}]`
	for _, tc := range []struct{ zone, want string }{
		{"America/New_York", "Du hast heute 1 Stunde gelernt."},
		{"Europe/Berlin", "Du hast heute noch nicht gelernt."},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			req := intent("StudyTimeIntent", "de-DE", map[string]string{"TimePeriod": "heute"})
			req.Location, req.Now = zone(tc.zone), at
			got := run(t, req, newServer(map[string]reply{"/api/sessions/history": ok(body)}))
			if !strings.HasPrefix(got.Speech, tc.want) {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
		})
	}
}

func TestStudyTimeAwareTimestamps(t *testing.T) {
	// "...Z" is an instant: 10:00Z-10:45Z is 12:00-12:45 in Berlin in summer, in the future
	// relative to now = 11:00 Berlin = 09:00Z, so nothing has elapsed yet.
	req := intent("StudyTimeIntent", "en-US", map[string]string{"TimePeriod": "today"})
	req.Now = time.Date(2026, 8, 30, 11, 0, 0, 0, berlin)
	body := `[{"startTime":"2026-08-30T10:00:00Z","endTime":"2026-08-30T10:45:00Z"},` +
		`{"startTime":"2026-08-30T08:00:00+02:00","endTime":"2026-08-30T08:30:00.5+02:00"}]`
	got := run(t, req, newServer(map[string]reply{"/api/sessions/history": ok(body)}))
	if want := answerOf("You've studied 30 minutes today.", followEN); got.Speech != want {
		t.Errorf("speech = %q, want %q", got.Speech, want)
	}
}

func TestRecentSessions(t *testing.T) {
	tests := []struct {
		name, locale, body, want string
	}{
		{"names", "de-DE", `[{"courseName":"Analysis"},{"courseName":"Lineare Algebra"},{"courseName":"Statistik"}]`,
			"In den letzten sieben Tagen hattest du 3 Lernsessions, zuletzt in: Analysis, Lineare Algebra, Statistik."},
		{"none", "de-DE", `[]`, "Du hast in den letzten sieben Tagen keine Lernsessions gehabt."},
		{"single without a name", "de-DE", `[{"courseName":null}]`, "In den letzten sieben Tagen hattest du 1 Lernsession."},
		{"only the first five count for names", "en-US",
			`[{"courseName":"A"},{"courseName":"B"},{"courseName":"C"},{"courseName":"D"},{"courseName":"E"},{"courseName":"F"}]`,
			"In the last seven days you've had 6 study sessions, most recently in: A, B, C, D, E."},
		{"en none", "en-GB", `[]`, "You haven't had any study sessions in the last seven days."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/sessions/history": ok(tc.body)})
			got := run(t, intent("RecentSessionsIntent", tc.locale, nil), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			if c := server.first(); c.query.Get("days") != "7" || c.query.Has("onlyCompleted") {
				t.Errorf("query = %v, want days=7 only", c.query)
			}
		})
	}
}

func TestNextSession(t *testing.T) {
	sessions := `[
	  {"startTime":"2026-09-09T14:00:00","courseName":"Statistik"},
	  {"startTime":"2026-08-27T09:00:00","courseName":"AltesFach"},
	  {"startTime":"2026-09-01T17:15:00","courseName":"Analysis"},
	  {"startTime":"2026-08-30T11:00:00","courseName":"NochAelter"}]`
	tests := []struct{ name, locale, body, want string }{
		{"de nearest future session", "de-DE", sessions,
			"Deine nächste Lernsession ist am 1. September um 17:15 Uhr für Analysis."},
		{"en-US", "en-US", sessions, "Your next study session is on September 1 at 5:15 PM for Analysis."},
		{"en-GB", "en-GB", sessions, "Your next study session is on 1 September at 17:15 for Analysis."},
		{"no course name", "en-US", `[{"startTime":"2026-12-02T08:05:00"}]`,
			"Your next study session is on December 2 at 8:05 AM."},
		{"en-GB december", "en-GB", `[{"startTime":"2026-12-02T08:05:00"}]`,
			"Your next study session is on 2 December at 08:05."},
		{"de december", "de-DE", `[{"startTime":"2026-12-02T08:05:00"}]`,
			"Deine nächste Lernsession ist am 2. Dezember um 08:05 Uhr."},
		{"only past", "de-DE", `[{"startTime":"2026-08-29T10:00:00"}]`, "Du hast aktuell keine geplante Lernsession in StudyAtrium."},
		{"none", "de-DE", `[]`, "Du hast aktuell keine geplante Lernsession in StudyAtrium."},
		{"en none", "en-US", `[]`, "You don't have any study session scheduled in StudyAtrium right now."},
		{"aware timestamp is converted to the server zone", "de-DE", `[{"startTime":"2026-09-01T12:00:00Z"}]`,
			"Deine nächste Lernsession ist am 1. September um 14:00 Uhr."},
		{"equal start keeps the first", "en-US",
			`[{"startTime":"2026-09-01T09:00:00","courseName":"First"},{"startTime":"2026-09-01T09:00:00","courseName":"Second"}]`,
			"Your next study session is on September 1 at 9:00 AM for First."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/sessions": ok(tc.body)})
			got := run(t, intent("NextSessionIntent", tc.locale, nil), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			if got.EndSession || got.Reprompt == "" {
				t.Errorf("session not kept open: %+v", got)
			}
		})
	}
}

func TestNextSessionUsesTheServersTimeZone(t *testing.T) {
	// A session at the naive local time 04:00 on Aug 31 is 5 hours ahead in New York (now =
	// Aug 30 23:00) and 1 hour behind in Berlin (now = Aug 31 05:00).
	at := time.Date(2026, 8, 31, 3, 0, 0, 0, time.UTC)
	body := `[{"startTime":"2026-08-31T04:00:00"}]`
	for _, tc := range []struct{ zone, want string }{
		{"America/New_York", "Your next study session is on August 31 at 4:00 AM."},
		{"Europe/Berlin", "You don't have any study session scheduled in StudyAtrium right now."},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			req := intent("NextSessionIntent", "en-US", nil)
			req.Location, req.Now = zone(tc.zone), at
			got := run(t, req, newServer(map[string]reply{"/api/sessions": ok(body)}))
			if !strings.HasPrefix(got.Speech, tc.want) {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
		})
	}
}

func TestCourseGoalsProgramsAndNotes(t *testing.T) {
	tests := []struct {
		name, intent, locale, path, body string
		slots                            map[string]string
		want                             string
	}{
		{"goals", "CourseGoalsIntent", "de-DE", "/api/coursegoals",
			`[{"id":1,"completedAt":null},{"id":2,"completedAt":"2026-08-20T10:00:00"},{"id":3,"completedAt":null}]`, nil,
			"Du hast 3 Lernziele in StudyAtrium, davon sind 2 noch offen."},
		{"goals one open", "CourseGoalsIntent", "de-DE", "/api/coursegoals",
			`[{"completedAt":"x"},{"completedAt":""}]`, nil, "Du hast 2 Lernziele in StudyAtrium, davon ist 1 noch offen."},
		{"goals none", "CourseGoalsIntent", "de-DE", "/api/coursegoals", `[]`, nil,
			"Du hast aktuell keine Lernziele in StudyAtrium angelegt."},
		{"en goals", "CourseGoalsIntent", "en-US", "/api/coursegoals",
			`[{"id":1,"completedAt":null},{"id":2,"completedAt":"2026-01-01T00:00:00"}]`, nil,
			"You have 2 study goals in StudyAtrium, 1 of which is still open."},
		{"en goals many open", "CourseGoalsIntent", "en-GB", "/api/coursegoals", `[{},{},{}]`, nil,
			"You have 3 study goals in StudyAtrium, 3 of which are still open."},
		{"en goals none", "CourseGoalsIntent", "en-US", "/api/coursegoals", `[]`, nil,
			"You don't have any study goals set up in StudyAtrium yet."},
		{"programs", "StudyProgramsIntent", "de-DE", "/api/studyprograms",
			`[{"name":"Informatik"},{"name":"Mathematik"}]`, nil, "Du hast 2 Studiengänge in StudyAtrium: Informatik, Mathematik."},
		{"programs without a name", "StudyProgramsIntent", "de-DE", "/api/studyprograms", `[{"id":1}]`, nil,
			"Du hast 1 Studiengang in StudyAtrium: -."},
		{"programs none", "StudyProgramsIntent", "de-DE", "/api/studyprograms", `[]`, nil,
			"Du hast aktuell keinen Studiengang in StudyAtrium angelegt."},
		{"en programs", "StudyProgramsIntent", "en-US", "/api/studyprograms", `[{"name":"Physics"}]`, nil,
			"You have 1 study program in StudyAtrium: Physics."},
		{"en programs none", "StudyProgramsIntent", "en-US", "/api/studyprograms", `[]`, nil,
			"You don't have any study program set up in StudyAtrium yet."},
		{"notes", "NotesOverviewIntent", "de-DE", "/api/notes", `[{"id":1},{"id":2},{"id":3},{"id":4}]`, nil,
			"Du hast insgesamt 4 Notizen in StudyAtrium."},
		{"one note", "NotesOverviewIntent", "de-DE", "/api/notes", `[{"id":1}]`, nil, "Du hast insgesamt 1 Notiz in StudyAtrium."},
		{"no notes", "NotesOverviewIntent", "de-DE", "/api/notes", `[]`, nil, "Du hast aktuell keine Notizen in StudyAtrium."},
		{"en notes", "NotesOverviewIntent", "en-US", "/api/notes", `[{},{}]`, nil, "You have 2 notes in total in StudyAtrium."},
		{"en no notes", "NotesOverviewIntent", "en-US", "/api/notes", `[]`, nil, "You don't have any notes in StudyAtrium right now."},
		{"search found", "SearchNotesIntent", "de-DE", "/api/notes/search", `[{"title":"Ableitungen"},{"title":"Integrale"}]`,
			map[string]string{"SearchQuery": "Analysis"},
			"Ich habe 2 Notizen zu Analysis gefunden, unter anderem: Ableitungen, Integrale."},
		{"search none", "SearchNotesIntent", "de-DE", "/api/notes/search", `[]`,
			map[string]string{"SearchQuery": "Quantenphysik"}, "Ich habe keine Notizen zu Quantenphysik gefunden."},
		{"en search found", "SearchNotesIntent", "en-US", "/api/notes/search", `[{"title":"A"},{}]`,
			map[string]string{"SearchQuery": "math"}, "I found 2 notes about math, including: A, -."},
		{"en search none", "SearchNotesIntent", "en-GB", "/api/notes/search", `[]`,
			map[string]string{"SearchQuery": "math"}, "I couldn't find any notes about math."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{tc.path: ok(tc.body)})
			got := run(t, intent(tc.intent, tc.locale, tc.slots), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			if c := server.first(); c.path != tc.path || c.method != "GET" {
				t.Errorf("call = %+v", c)
			}
		})
	}
}

func TestSearchNotesQuery(t *testing.T) {
	server := newServer(map[string]reply{"/api/notes/search": ok(`[]`)})
	run(t, intent("SearchNotesIntent", "de-DE", map[string]string{"SearchQuery": "Analysis & mehr"}), server)
	if q := server.first().query.Get("q"); q != "Analysis & mehr" {
		t.Errorf("q = %q", q)
	}
}

func TestEmptySlotsAskWithoutCallingTheServer(t *testing.T) {
	tests := []struct {
		name, intent, locale string
		slots                map[string]string
		want                 string
	}{
		{"search empty", "SearchNotesIntent", "de-DE", map[string]string{"SearchQuery": ""}, "Wonach genau soll ich in deinen Notizen suchen?"},
		{"search blank", "SearchNotesIntent", "de-DE", map[string]string{"SearchQuery": "   "}, "Wonach genau soll ich in deinen Notizen suchen?"},
		{"search missing", "SearchNotesIntent", "en-US", nil, "What exactly should I search your notes for?"},
		{"note empty", "CreateNoteIntent", "de-DE", map[string]string{"NoteContent": ""}, "Was soll ich mir für dich notieren?"},
		{"note missing", "CreateNoteIntent", "en-GB", nil, "What should I note down for you?"},
		{"program empty", "ProgramProgressIntent", "de-DE", map[string]string{"ProgramName": ""}, "Für welchen Studiengang möchtest du den Fortschritt wissen?"},
		{"program missing", "ProgramProgressIntent", "en-US", nil, "Which study program would you like to know your progress in?"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(nil)
			got := run(t, intent(tc.intent, tc.locale, tc.slots), server)
			if got.Speech != tc.want || got.Reprompt != tc.want || got.EndSession {
				t.Errorf("got %+v, want a question %q", got, tc.want)
			}
			if n := server.callCount(); n != 0 {
				t.Errorf("%d server calls, want none", n)
			}
		})
	}
}

func TestCreateNote(t *testing.T) {
	tests := []struct {
		name, locale, title, saved string
	}{
		{"de", "de-DE", "Alexa-Notiz vom 30.08.2026", "Notiz gespeichert."},
		{"en-US", "en-US", "Alexa note from 08/30/2026", "Note saved."},
		{"en-GB", "en-GB", "Alexa note from 30/08/2026", "Note saved."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/notes": {status: 201, body: `{"id":1}`}})
			got := run(t, intent("CreateNoteIntent", tc.locale, map[string]string{"NoteContent": "Kauf Milch"}), server)
			if !strings.HasPrefix(got.Speech, tc.saved+" ") || got.Outcome != ports.OutcomeAnswer {
				t.Errorf("got %+v", got)
			}
			c := server.first()
			if c.method != "POST" || c.path != "/api/notes" {
				t.Fatalf("call = %+v", c)
			}
			var body map[string]string
			if err := json.Unmarshal([]byte(c.body), &body); err != nil {
				t.Fatal(err)
			}
			if body["title"] != tc.title || body["content"] != "Kauf Milch" || len(body) != 2 {
				t.Errorf("body = %v", body)
			}
		})
	}
}

func TestCreateNoteWithoutAnswerBody(t *testing.T) {
	// The write counts as done on any 2xx; the answer's body is never read.
	server := newServer(map[string]reply{"/api/notes": {status: 204}})
	got := run(t, intent("CreateNoteIntent", "en-US", map[string]string{"NoteContent": "x"}), server)
	if !strings.HasPrefix(got.Speech, "Note saved.") {
		t.Errorf("speech = %q", got.Speech)
	}
}

func TestUnavailableNoticeAndLinkNotice(t *testing.T) {
	s := New()
	tests := []struct {
		locale string
		n      ports.Notice
		want   string
	}{
		{"de-DE", ports.NoticeLinkRequired, "Dafür muss dein StudyAtrium-Konto erst verknüpft werden. Ich habe dir dazu einen Link in der Alexa-App geschickt."},
		{"en-US", ports.NoticeLinkRequired, "You need to link your StudyAtrium account first. I've sent a link to the Alexa app."},
		{"en-GB", ports.NoticeLinkRequired, "You need to link your StudyAtrium account first. I've sent a link to the Alexa app."},
		{"de-DE", ports.NoticeUnavailable, "Study Atrium ist gerade nicht verfügbar. Bitte versuch es später noch mal."},
		{"en-GB", ports.NoticeUnavailable, "Study Atrium isn't available right now. Please try again later."},
	}
	for _, tc := range tests {
		if got := s.Notice(tc.locale, tc.n); got != tc.want {
			t.Errorf("Notice(%q, %q) = %q, want %q", tc.locale, tc.n, got, tc.want)
		}
	}
}

func TestEnGBIsEnglish(t *testing.T) {
	// The old skill answered every locale but de-DE and en-US in German.
	server := newServer(map[string]reply{"/api/courses": ok(`[{}]`)})
	got := run(t, intent("CoursesIntent", "en-GB", nil), server)
	if want := answerOf("You currently have 1 course in StudyAtrium.", followEN); got.Speech != want {
		t.Errorf("speech = %q, want %q", got.Speech, want)
	}
}

func TestContextAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	server := newServer(map[string]reply{"/api/courses": ok(`[]`), "/api/notes": ok(`{}`)})
	for _, req := range []ports.SkillRequest{
		intent("CoursesIntent", "en-US", nil),
		intent("CreateNoteIntent", "en-US", map[string]string{"NoteContent": "x"}),
	} {
		got, err := New().Handle(ctx, req, server)
		if err != nil || got.Outcome != ports.OutcomeUnavailable {
			t.Errorf("%s: got %+v, %v", req.Intent, got, err)
		}
	}
	if n := server.callCount(); n != 0 {
		t.Errorf("%d server calls with a cancelled context", n)
	}
}
