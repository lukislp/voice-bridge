package studyatrium

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// studyTimeRequest is a StudyTimeIntent with the TimePeriod slot set to slot.
func studyTimeRequest(locale string, slot ports.Slot) ports.SkillRequest {
	req := intent("StudyTimeIntent", locale, nil)
	req.Slots = map[string]ports.Slot{"TimePeriod": slot}
	return req
}

// callAt returns the i-th recorded call.
func (f *fakeServer) callAt(i int) call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

func TestStudyTimeFromTheSummary(t *testing.T) {
	// now is Sunday 2026-08-30 12:00 in Berlin: yesterday ends 2026-08-29T23:59:59, the previous
	// month 2026-07-31T23:59:59.
	const summary = `{"hours":{"today":1.25,"week":8.5,"month":20,"total":300},"weeklyReport":{"hours":0.75}}`
	tests := []struct {
		name    string
		slot    ports.Slot
		locale  string
		body    string
		wantNow string // the now query parameter, "" for none
		want    string
	}{
		{"today is the summary's day", ports.Slot{Value: "heute"}, "de-DE", summary, "",
			"Du hast heute 1 Stunde und 15 Minuten gelernt."},
		{"no slot means today", ports.Slot{}, "en-US", summary, "", "You've studied 1 hour and 15 minutes today."},
		{"yesterday is the summary's day as of its last second", ports.Slot{Value: "gestern"}, "de-DE",
			`{"hours":{"today":2}}`, "2026-08-29T23:59:59", "Du hast gestern 2 Stunden gelernt."},
		{"en yesterday", ports.Slot{Value: "yesterday"}, "en-GB", `{"hours":{"today":0}}`, "2026-08-29T23:59:59",
			"You didn't study yesterday."},
		{"this week is the summary's week", ports.Slot{Value: "diese Woche"}, "de-DE", summary, "",
			"Du hast diese Woche 8 Stunden und 30 Minuten gelernt."},
		{"this month is the summary's month", ports.Slot{Value: "diesen Monat"}, "de-DE", summary, "",
			"Du hast diesen Monat 20 Stunden gelernt."},
		{"last week is the last completed week", ports.Slot{Value: "letzte Woche"}, "de-DE", summary, "",
			"Du hast letzte Woche 45 Minuten gelernt."},
		{"last month is the month of the previous month's last second", ports.Slot{Value: "letzten Monat"}, "de-DE",
			`{"hours":{"week":0,"month":1}}`, "2026-07-31T23:59:59", "Du hast letzten Monat 1 Stunde gelernt."},
		{"en this week", ports.Slot{Value: "this week"}, "en-US", summary, "",
			"You've studied 8 hours and 30 minutes this week."},
		{"en last week is past", ports.Slot{Value: "last week"}, "en-GB", `{"weeklyReport":{"hours":2}}`, "",
			"You studied 2 hours last week."},
		{"zero hours", ports.Slot{Value: "this month"}, "en-US", `{"hours":{"week":0,"month":0}}`, "",
			"You haven't studied this month yet."},
		{"rounded to the minute like the dashboard", ports.Slot{Value: "this week"}, "en-US",
			`{"hours":{"week":1.9999}}`, "", "You've studied 2 hours this week."},
		{"half a minute rounds up", ports.Slot{Value: "this week"}, "en-US",
			`{"hours":{"week":0.0084}}`, "", "You've studied 1 minute this week."},
		{"under half a minute is nothing", ports.Slot{Value: "this week"}, "en-US",
			`{"hours":{"week":0.008}}`, "", "You haven't studied this week yet."},
		{"resolved id wins over the spoken value", ports.Slot{Value: "heute", ResolvedID: "last_month"}, "de-DE",
			`{"hours":{"month":0}}`, "2026-07-31T23:59:59", "Du hast letzten Monat nicht gelernt."},
		{"unknown resolved id falls back to the value", ports.Slot{Value: "this month", ResolvedID: "bogus"}, "en-GB",
			`{"hours":{"month":3}}`, "", "You've studied 3 hours this month."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{"/api/metrics/summary": ok(tc.body)})
			got := run(t, studyTimeRequest(tc.locale, tc.slot), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") || got.Outcome != ports.OutcomeAnswer {
				t.Errorf("speech = %q (%s), want prefix %q", got.Speech, got.Outcome, tc.want)
			}
			if p := server.paths(); !slices.Equal(p, []string{"/api/metrics/summary"}) {
				t.Fatalf("paths = %v, want the summary only", p)
			}
			// No program parameter: the summary covers the active study program.
			q := server.first().query
			if q.Has("program") || q.Get("now") != tc.wantNow || len(q) > 1 {
				t.Errorf("query = %v, want now=%q only", q, tc.wantNow)
			}
		})
	}
}

func TestStudyTimeUnknownPeriod(t *testing.T) {
	for _, tc := range []struct{ locale, value, want string }{
		{"de-DE", "vorgestern", "Ich kann dir sagen, wie lange du heute, gestern, diese oder letzte Woche und " +
			"diesen oder letzten Monat gelernt hast."},
		{"en-US", "the day before yesterday", "I can tell you how long you've studied today, yesterday, " +
			"this or last week, and this or last month."},
		{"en-GB", "tomorrow", "I can tell you how long you've studied today, yesterday, this or last week, " +
			"and this or last month."},
	} {
		server := newServer(nil)
		got := run(t, studyTimeRequest(tc.locale, ports.Slot{Value: tc.value}), server)
		if !strings.HasPrefix(got.Speech, tc.want+" ") || got.EndSession {
			t.Errorf("%s: speech = %q", tc.value, got.Speech)
		}
		if n := server.callCount(); n != 0 {
			t.Errorf("%s: %d server calls", tc.value, n)
		}
	}
}

func TestStudyTimeLastMonthAcrossTheYear(t *testing.T) {
	req := studyTimeRequest("en-US", ports.Slot{Value: "last month"})
	req.Now = time.Date(2027, 1, 1, 0, 30, 0, 0, berlin)
	server := newServer(map[string]reply{"/api/metrics/summary": ok(`{"hours":{"month":4}}`)})
	run(t, req, server)
	if got := server.first().query.Get("now"); got != "2026-12-31T23:59:59" {
		t.Errorf("now = %q", got)
	}
}

func TestStudyTimeYesterdayAcrossTheMonth(t *testing.T) {
	req := studyTimeRequest("de-DE", ports.Slot{Value: "gestern"})
	req.Now = time.Date(2026, 9, 1, 0, 30, 0, 0, berlin)
	server := newServer(map[string]reply{"/api/metrics/summary": ok(`{"hours":{"today":1}}`)})
	run(t, req, server)
	if got := server.first().query.Get("now"); got != "2026-08-31T23:59:59" {
		t.Errorf("now = %q", got)
	}
}

func TestStudyTimeSummaryFailuresMapToOutcomes(t *testing.T) {
	failures := []struct {
		reply   reply
		outcome ports.Outcome
	}{
		{reply{status: 401}, ports.OutcomeLinkRequired},
		{reply{status: 403}, ports.OutcomePermissionMissing},
		{reply{status: 500}, ports.OutcomeUnavailable},
		{reply{status: 200, body: `[]`}, ports.OutcomeUnavailable},
	}
	for _, id := range []string{"today", "yesterday", "this_week", "last_week", "this_month", "last_month"} {
		for _, f := range failures {
			server := newServer(map[string]reply{"/api/metrics/summary": f.reply})
			got := run(t, studyTimeRequest("de-DE", ports.Slot{ResolvedID: id}), server)
			if got.Outcome != f.outcome {
				t.Errorf("%s/%d: outcome %q, want %q", id, f.reply.status, got.Outcome, f.outcome)
			}
		}
	}
}

func TestStudyTimeSummaryWithoutTheFigureIsAFailure(t *testing.T) {
	// "Not studied" for a figure the server did not send would be a wrong answer. (A missing
	// hours.today is no failure: an older server, see TestStudyTimeOnAServerWithoutHoursToday.)
	for _, body := range []string{`{}`, `{"hours":null}`, `{"hours":{"week":"8"}}`, `{"hours":[]}`} {
		server := newServer(map[string]reply{"/api/metrics/summary": ok(body)})
		got := run(t, studyTimeRequest("en-US", ports.Slot{Value: "this week"}), server)
		if got.Outcome != ports.OutcomeUnavailable {
			t.Errorf("%s: outcome %q, speech %q", body, got.Outcome, got.Speech)
		}
	}
}

// olderSummary is the summary of a server without hours.today.
const olderSummary = `{"hours":{"week":3,"month":9}}`

func TestStudyTimeOnAServerWithoutHoursToday(t *testing.T) {
	at := func(d time.Duration) string { return naive(now.Add(d)) }
	session := func(course, start, end string, completed bool) string {
		c := "false"
		if completed {
			c = "true"
		}
		return `{"courseId":` + course + `,"startTime":"` + start + `","endTime":"` + end + `","isCompleted":` + c + `}`
	}
	const courses = `[{"id":1},{"id":2}]`
	yesterday := func(h, m int) string { return naive(time.Date(2026, 8, 29, h, m, 0, 0, berlin)) }
	tests := []struct {
		name, locale string
		slot         ports.Slot
		history      string
		wantDays     string
		wantCourses  bool // the active program's courses are asked for
		want         string
	}{
		{"a passed session counts in full", "de-DE", ports.Slot{Value: "heute"},
			`[` + session("1", at(-2*time.Hour), at(-2*time.Hour+45*time.Minute), false) + `]`,
			"1", true, "Du hast heute 45 Minuten gelernt."},
		{"a running session does not count yet", "de-DE", ports.Slot{Value: "heute"},
			`[` + session("1", at(-2*time.Hour), at(time.Hour), false) + `]`,
			"1", false, "Du hast heute noch nicht gelernt."},
		{"a timer-completed session counts with its scheduled length", "de-DE", ports.Slot{Value: "heute"},
			`[` + session("2", at(-time.Hour), at(time.Hour), true) + `]`,
			"1", true, "Du hast heute 2 Stunden gelernt."},
		{"a session ending exactly now counts", "en-US", ports.Slot{Value: "today"},
			`[` + session("1", at(-time.Hour), at(0), false) + `]`,
			"1", true, "You've studied 1 hour today."},
		{"other programs' courses do not count", "de-DE", ports.Slot{Value: "heute"},
			`[` + session("1", at(-3*time.Hour), at(-2*time.Hour), false) + `,` +
				session("99", at(-2*time.Hour), at(-time.Hour), false) + `,` +
				`{"startTime":"` + at(-time.Hour) + `","endTime":"` + at(-30*time.Minute) + `"}]`,
			"1", true, "Du hast heute 1 Stunde gelernt."},
		{"yesterday does not count for today", "en-GB", ports.Slot{Value: "today"},
			`[` + session("1", yesterday(23, 0), naive(time.Date(2026, 8, 30, 1, 0, 0, 0, berlin)), false) + `]`,
			"1", false, "You haven't studied today yet."},
		{"yesterday is counted as of its end", "de-DE", ports.Slot{Value: "gestern"},
			`[` + session("1", yesterday(10, 0), yesterday(11, 30), false) + `,` +
				session("1", yesterday(23, 0), naive(time.Date(2026, 8, 30, 1, 0, 0, 0, berlin)), false) + `,` +
				session("2", at(-3*time.Hour), at(-2*time.Hour), false) + `]`,
			"2", true, "Du hast gestern 1 Stunde und 30 Minuten gelernt."},
		{"sums sessions", "en-US", ports.Slot{Value: "today"},
			`[` + session("1", at(-4*time.Hour), at(-3*time.Hour), false) + `,` +
				session("2", at(-2*time.Hour), at(-90*time.Minute), true) + `]`,
			"1", true, "You've studied 1 hour and 30 minutes today."},
		{"no sessions", "en-US", ports.Slot{}, `[]`, "1", false, "You haven't studied today yet."},
		{"sessions without usable times are skipped", "de-DE", ports.Slot{Value: "heute"},
			`[{"courseId":1,"startTime":"junk","endTime":"` + at(-time.Hour) + `"},` +
				`{"courseId":1,"startTime":"` + at(-2*time.Hour) + `"},{"startTime":7},"x"]`,
			"1", false, "Du hast heute noch nicht gelernt."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(map[string]reply{
				"/api/metrics/summary":  ok(olderSummary),
				"/api/sessions/history": ok(tc.history),
				"/api/courses":          ok(courses),
			})
			got := run(t, studyTimeRequest(tc.locale, tc.slot), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			want := []string{"/api/metrics/summary", "/api/sessions/history"}
			if tc.wantCourses {
				want = append(want, "/api/courses")
			}
			if p := server.paths(); !slices.Equal(p, want) {
				t.Fatalf("paths = %v, want %v", p, want)
			}
			if q := server.callAt(1).query; q.Get("days") != tc.wantDays || q.Get("onlyCompleted") != "false" || len(q) != 2 {
				t.Errorf("history query = %v, want days=%s onlyCompleted=false", q, tc.wantDays)
			}
			if tc.wantCourses {
				if q := server.callAt(2).query; len(q) != 0 {
					t.Errorf("courses query = %v, want none (the active program)", q)
				}
			}
		})
	}
}

func TestStudyTimeTodayCoursesFailure(t *testing.T) {
	server := newServer(map[string]reply{
		"/api/metrics/summary": ok(olderSummary),
		"/api/sessions/history": ok(`[{"courseId":1,"startTime":"` + naive(now.Add(-2*time.Hour)) +
			`","endTime":"` + naive(now.Add(-time.Hour)) + `"}]`),
		"/api/courses": {status: 403},
	})
	got := run(t, studyTimeRequest("en-US", ports.Slot{Value: "today"}), server)
	if got.Outcome != ports.OutcomePermissionMissing {
		t.Errorf("outcome = %q", got.Outcome)
	}
}

func TestStudyTimeTodayUsesTheServersTimeZone(t *testing.T) {
	// 2026-08-31 03:00 UTC is 23:00 on Aug 30 in New York and 05:00 on Aug 31 in Berlin. A
	// session at the naive local time 04:00-05:00 on Aug 30 is today in New York, yesterday in
	// Berlin.
	at := time.Date(2026, 8, 31, 3, 0, 0, 0, time.UTC)
	body := `[{"courseId":1,"startTime":"2026-08-30T04:00:00","endTime":"2026-08-30T05:00:00"}]`
	for _, tc := range []struct{ zone, want string }{
		{"America/New_York", "Du hast heute 1 Stunde gelernt."},
		{"Europe/Berlin", "Du hast heute noch nicht gelernt."},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			req := studyTimeRequest("de-DE", ports.Slot{Value: "heute"})
			req.Location, req.Now = zone(tc.zone), at
			got := run(t, req, newServer(map[string]reply{
				"/api/metrics/summary":  ok(olderSummary),
				"/api/sessions/history": ok(body), "/api/courses": ok(`[{"id":1}]`),
			}))
			if !strings.HasPrefix(got.Speech, tc.want) {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
		})
	}
}

func TestStudyTimeLastMonthUsesTheServersTimeZone(t *testing.T) {
	// 2026-09-01 02:00 UTC is still August in New York: last month is July there, August in
	// Berlin.
	at := time.Date(2026, 9, 1, 2, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ zone, want string }{
		{"America/New_York", "2026-07-31T23:59:59"},
		{"Europe/Berlin", "2026-08-31T23:59:59"},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			req := studyTimeRequest("en-US", ports.Slot{Value: "last month"})
			req.Location, req.Now = zone(tc.zone), at
			server := newServer(map[string]reply{"/api/metrics/summary": ok(`{"hours":{"month":1}}`)})
			run(t, req, server)
			if got := server.first().query.Get("now"); got != tc.want {
				t.Errorf("now = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStudyTimeTodayAwareTimestamps(t *testing.T) {
	// "...Z" is an instant: 10:00Z-10:45Z is 12:00-12:45 in Berlin in summer, after now = 11:00
	// Berlin, so it has not been studied yet.
	req := studyTimeRequest("en-US", ports.Slot{Value: "today"})
	req.Now = time.Date(2026, 8, 30, 11, 0, 0, 0, berlin)
	body := `[{"courseId":1,"startTime":"2026-08-30T10:00:00Z","endTime":"2026-08-30T10:45:00Z"},` +
		`{"courseId":1,"startTime":"2026-08-30T08:00:00+02:00","endTime":"2026-08-30T08:30:00.5+02:00"}]`
	got := run(t, req, newServer(map[string]reply{
		"/api/metrics/summary": ok(olderSummary), "/api/sessions/history": ok(body), "/api/courses": ok(`[{"id":1}]`),
	}))
	if want := answerOf("You've studied 30 minutes today.", followEN); got.Speech != want {
		t.Errorf("speech = %q, want %q", got.Speech, want)
	}
}
