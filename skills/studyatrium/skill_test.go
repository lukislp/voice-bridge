package studyatrium

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestBuiltInsAndStaticIntents(t *testing.T) {
	const (
		helpDE = "Study Atrium liest deine Lerndaten von deinem eigenen StudyAtrium-Server. Ich sage dir, " +
			"wie lange du heute, gestern, diese oder letzte Woche und diesen oder letzten Monat gelernt hast, " +
			"welche Kurse du im aktuellen Semester hast, wann deine nächste Lernsession ist, wie weit du in " +
			"deinem Studiengang bist, wie viele Lernziele noch offen sind und ob dein Fokus-Timer läuft. " +
			"Ich kann deine Notizen durchsuchen und eine neue Notiz anlegen. Was möchtest du wissen?"
		helpEN = "Study Atrium reads your study data from your own StudyAtrium server. I can tell you how long " +
			"you've studied today, yesterday, this or last week, and this or last month, which courses you " +
			"have this semester, when your next study session is, how far you are in your study program, " +
			"how many study goals are still open and whether your focus timer is running. I can also search " +
			"your notes and create a new note. What would you like to know?"
		helpRepromptDE = "Du kannst zum Beispiel fragen, wie lange du diese Woche gelernt hast. Was möchtest du wissen?"
		helpRepromptEN = "For example, ask how long you've studied this week. What would you like to know?"
		askDE          = "Was möchtest du wissen?"
		askEN          = "What would you like to know?"
		fallbackDE     = "Das habe ich nicht verstanden. Du kannst zum Beispiel fragen, wie lange du diese Woche " +
			"gelernt hast. Was möchtest du wissen?"
		fallbackEN = "I didn't get that. You can ask, for example, how long you've studied this week. " +
			"What would you like to know?"
	)
	other := ports.SkillRequest{Kind: "other", Locale: "en-US", Linked: true}
	tests := []struct {
		name             string
		req              ports.SkillRequest
		speech, reprompt string // reprompt "" means the session ends
	}{
		{"launch de", ports.SkillRequest{Kind: ports.KindLaunch, Locale: "de-DE"},
			"Willkommen bei Study Atrium. Du kannst nach deiner Lernzeit, deinen Kursen, deiner nächsten " +
				"Lernsession oder deinen Notizen fragen. Was möchtest du wissen?", askDE},
		{"launch en-GB", ports.SkillRequest{Kind: ports.KindLaunch, Locale: "en-GB"},
			"Welcome to Study Atrium. You can ask about your study time, your courses, your next " +
				"study session or your notes. What would you like to know?", askEN},
		{"test de", intent("TestIntent", "de-DE", nil),
			answerOf("Verbindung funktioniert. Study Atrium ist bereit.", followDE), followDE},
		{"test en-US", intent("TestIntent", "en-US", nil),
			answerOf("Connection is working. Study Atrium is ready.", followEN), followEN},
		{"help de", intent("AMAZON.HelpIntent", "de-DE", nil), helpDE, helpRepromptDE},
		{"help en", intent("AMAZON.HelpIntent", "en-US", nil), helpEN, helpRepromptEN},
		{"fallback de", intent("AMAZON.FallbackIntent", "de-DE", nil), fallbackDE, helpRepromptDE},
		{"unknown intent answers like fallback", intent("SomethingElseIntent", "en-US", nil), fallbackEN, helpRepromptEN},
		{"unknown kind answers like fallback", other, fallbackEN, helpRepromptEN},
		{"navigate home de", intent("AMAZON.NavigateHomeIntent", "de-DE", nil),
			"Du bist bereits bei Study Atrium. Was möchtest du wissen?", askDE},
		{"navigate home en", intent("AMAZON.NavigateHomeIntent", "en-GB", nil),
			"You're already at Study Atrium. What would you like to know?", askEN},
		{"yes de", intent("AMAZON.YesIntent", "de-DE", nil), askDE, helpRepromptDE},
		{"yes en", intent("AMAZON.YesIntent", "en-GB", nil), askEN, helpRepromptEN},
		{"no de", intent("AMAZON.NoIntent", "de-DE", nil), "Bis bald.", ""},
		{"no en", intent("AMAZON.NoIntent", "en-US", nil), "See you soon.", ""},
		{"stop de", intent("AMAZON.StopIntent", "de-DE", nil), "Bis bald.", ""},
		{"cancel en", intent("AMAZON.CancelIntent", "en-US", nil), "See you soon.", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(nil)
			got := run(t, tc.req, server)
			if got.Speech != tc.speech {
				t.Errorf("speech = %q, want %q", got.Speech, tc.speech)
			}
			if got.Reprompt != tc.reprompt || got.EndSession != (tc.reprompt == "") {
				t.Errorf("reprompt = %q, end = %v, want %q", got.Reprompt, got.EndSession, tc.reprompt)
			}
			if got.Reprompt != "" && got.Reprompt == got.Speech && len(got.Speech) > 60 {
				t.Errorf("a long text is its own reprompt: %q", got.Speech)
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

// TestQuestionsEndWithAQuestion: every text that keeps the session open as a question asks one.
func TestQuestionsEndWithAQuestion(t *testing.T) {
	for _, locale := range []string{"de-DE", "en-US", "en-GB"} {
		for _, name := range []string{"AMAZON.HelpIntent", "AMAZON.FallbackIntent", "AMAZON.NavigateHomeIntent", "AMAZON.YesIntent"} {
			got := run(t, intent(name, locale, nil), newServer(nil))
			if !strings.HasSuffix(got.Speech, "?") || !strings.HasSuffix(got.Reprompt, "?") {
				t.Errorf("%s %s: %q / %q", locale, name, got.Speech, got.Reprompt)
			}
		}
		launch := run(t, ports.SkillRequest{Kind: ports.KindLaunch, Locale: locale}, newServer(nil))
		if !strings.HasSuffix(launch.Speech, "?") || !strings.HasSuffix(launch.Reprompt, "?") {
			t.Errorf("%s launch: %+v", locale, launch)
		}
	}
}

func TestWithoutALink(t *testing.T) {
	const (
		unlinkedDE = "Study Atrium beantwortet Fragen zu deinem Studium mit den Daten deines eigenen " +
			"StudyAtrium-Servers: deine Lernzeit, deine Kurse, deine nächste Lernsession und deine Notizen. " +
			"Dafür verknüpfst du den Skill in der Alexa-App mit deinem Server. " +
			"Ich habe dir dazu einen Link in der Alexa-App geschickt."
		unlinkedEN = "Study Atrium answers questions about your studies with the data of your own StudyAtrium " +
			"server: your study time, your courses, your next study session and your notes. To use it, link " +
			"the skill to your server in the Alexa app. I've sent a link to the Alexa app."
	)
	tests := []struct {
		intent, locale, speech string
		outcome                ports.Outcome
	}{
		{"AMAZON.HelpIntent", "de-DE", unlinkedDE, ports.OutcomeLinkRequired},
		{"AMAZON.HelpIntent", "en-GB", unlinkedEN, ports.OutcomeLinkRequired},
		{"AMAZON.FallbackIntent", "en-US", unlinkedEN, ports.OutcomeLinkRequired},
		{"AMAZON.NavigateHomeIntent", "de-DE", unlinkedDE, ports.OutcomeLinkRequired},
		{"AMAZON.YesIntent", "en-US", unlinkedEN, ports.OutcomeLinkRequired},
		{"AMAZON.NoIntent", "de-DE", "Bis bald.", ports.OutcomeAnswer},
		{"AMAZON.StopIntent", "en-US", "See you soon.", ports.OutcomeAnswer},
		{"AMAZON.CancelIntent", "de-DE", "Bis bald.", ports.OutcomeAnswer},
	}
	for _, tc := range tests {
		t.Run(tc.intent+"/"+tc.locale, func(t *testing.T) {
			req := intent(tc.intent, tc.locale, nil)
			req.Linked = false
			server := newServer(nil)
			got := run(t, req, server)
			if got.Speech != tc.speech || got.Outcome != tc.outcome || !got.EndSession || got.Reprompt != "" {
				t.Errorf("got %+v", got)
			}
			if n := server.callCount(); n != 0 {
				t.Errorf("%d server calls without a link", n)
			}
		})
	}
}

func TestLinkFree(t *testing.T) {
	s := New()
	for name := range handlers {
		want := strings.HasPrefix(name, "AMAZON.")
		if got := s.LinkFree(name); got != want {
			t.Errorf("LinkFree(%s) = %v, want %v: only the built-in intents work without the server", name, got, want)
		}
	}
	for name := range linkFree {
		if _, ok := handlers[name]; !ok {
			t.Errorf("link-free intent %s has no handler", name)
		}
	}
	if s.LinkFree("") || s.LinkFree("SomethingElseIntent") {
		t.Error("an unknown intent is link-free")
	}
}

func TestNilLocationDefaultsToUTC(t *testing.T) {
	// 2026-08-30T10:30:00 naive read in UTC is 30 minutes ago at now = 11:00 UTC (a server
	// without hours.today: the skill counts the day itself).
	req := intent("StudyTimeIntent", "en-US", map[string]string{"TimePeriod": "today"})
	req.Location = nil
	req.Now = time.Date(2026, 8, 30, 11, 0, 0, 0, time.UTC)
	server := newServer(map[string]reply{
		"/api/metrics/summary":  ok(`{"hours":{"week":1}}`),
		"/api/sessions/history": ok(`[{"courseId":1,"startTime":"2026-08-30T10:00:00","endTime":"2026-08-30T10:30:00"}]`),
		"/api/courses":          ok(`[{"id":1}]`),
	})
	got := run(t, req, server)
	if want := answerOf("You've studied 30 minutes today.", followEN); got.Speech != want {
		t.Errorf("speech = %q, want %q", got.Speech, want)
	}
}

func TestCourses(t *testing.T) {
	semester := func(number, count int) string {
		return `{"currentSemester":{"number":` + strconv.Itoa(number) + `,"courseCount":` + strconv.Itoa(count) +
			`,"courses":[]}}`
	}
	tests := []struct {
		name, locale, summary string
		courses               string // the course list, asked only from a server without currentSemester
		want                  string
	}{
		{"de current semester", "de-DE", semester(3, 6), "", "Im 3. Semester hast du 6 Kurse."},
		{"de one course", "de-DE", semester(1, 1), "", "Im 1. Semester hast du 1 Kurs."},
		{"en current semester", "en-US", semester(3, 6), "", "You have 6 courses in semester 3."},
		{"en-GB one course", "en-GB", semester(2, 1), "", "You have 1 course in semester 2."},
		{"de no active course", "de-DE", `{"currentSemester":null}`, "",
			"Du hast gerade keinen aktiven Kurs. Wähle in StudyAtrium die Kurse aus, die du belegst."},
		{"en no active course", "en-US", `{"currentSemester":null}`, "",
			"You don't have any active courses right now. Choose the courses you're taking in StudyAtrium."},
		{"an empty semester is no active course", "en-US", semester(2, 0), "",
			"You don't have any active courses right now. Choose the courses you're taking in StudyAtrium."},
		{"de older server: the program's modules", "de-DE", `{"hours":{"week":1}}`, `[{"id":1},{"id":2}]`,
			"Dein Studiengang hat 2 Module."},
		{"en older server: the program's modules", "en-GB", `{}`, `[{"id":1}]`, "Your study program has 1 module."},
		{"archived courses are not counted as modules", "en-GB", `{}`,
			`[{"id":100001,"archivedAt":"2026-12-01T10:00:00"},{"id":2,"archivedAt":null},{"id":3}]`,
			"Your study program has 2 modules."},
		{"only archived courses is no courses", "de-DE", `{}`,
			`[{"id":100001,"archivedAt":"2026-12-01T10:00:00"}]`,
			"Du hast aktuell keine Kurse in StudyAtrium angelegt."},
		{"older server without courses", "de-DE", `{}`, `[]`, "Du hast aktuell keine Kurse in StudyAtrium angelegt."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			replies := map[string]reply{"/api/metrics/summary": ok(tc.summary)}
			if tc.courses != "" {
				replies["/api/courses"] = ok(tc.courses)
			}
			server := newServer(replies)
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
			want := []string{"/api/metrics/summary"}
			if tc.courses != "" {
				want = append(want, "/api/courses")
			}
			if p := server.paths(); !slices.Equal(p, want) {
				t.Errorf("paths = %v, want %v", p, want)
			}
			if q := server.first().query; len(q) != 0 {
				t.Errorf("summary query = %v, want none (the active program)", q)
			}
		})
	}
}

func TestCoursesMalformedSemester(t *testing.T) {
	for _, body := range []string{
		`{"currentSemester":{"courseCount":2}}`, `{"currentSemester":{"number":0,"courseCount":2}}`,
		`{"currentSemester":{"number":2}}`, `{"currentSemester":"x"}`, `{"currentSemester":{"number":2,"courseCount":-1}}`,
	} {
		got := run(t, intent("CoursesIntent", "en-US", nil), newServer(map[string]reply{"/api/metrics/summary": ok(body)}))
		if got.Outcome != ports.OutcomeUnavailable {
			t.Errorf("%s: outcome %q, speech %q", body, got.Outcome, got.Speech)
		}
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

func TestRecentSessions(t *testing.T) {
	tests := []struct {
		name, locale, body, want string
	}{
		{"names", "de-DE", `[{"courseName":"Analysis"},{"courseName":"Lineare Algebra"},{"courseName":"Statistik"}]`,
			"In den letzten sieben Tagen hattest du 3 Lernsessions, zuletzt in: Analysis, Lineare Algebra, Statistik."},
		{"none", "de-DE", `[]`, "Du hast in den letzten sieben Tagen keine Lernsessions gehabt."},
		{"single without a name", "de-DE", `[{"courseName":null}]`, "In den letzten sieben Tagen hattest du 1 Lernsession."},
		{"distinct names, three at most", "en-US",
			`[{"courseName":"A"},{"courseName":"B"},{"courseName":"A"},{},{"courseName":"C"},{"courseName":"D"}]`,
			"In the last seven days you've had 6 study sessions, most recently in: A, B, C."},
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
	server := newServer(map[string]reply{"/api/metrics/summary": ok(`{"currentSemester":{"number":4,"courseCount":1}}`)})
	got := run(t, intent("CoursesIntent", "en-GB", nil), server)
	if want := answerOf("You have 1 course in semester 4.", followEN); got.Speech != want {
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
