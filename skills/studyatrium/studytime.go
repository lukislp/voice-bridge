package studyatrium

import (
	"math"
	"net/url"
	"slices"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

// Study time is the number the app's dashboard shows: calendar periods in the server's time
// zone (the week starts on Monday), only the courses of the active study program, and a session
// counts as studied once the timer completed it or its scheduled end has passed (StudyMetrics.
// IsStudied on the server). Every period the metrics summary covers comes from the server, which
// computes these numbers in one place; only "today" has no field there and is counted here with
// the same rules.

// summaryPath is the server's metrics summary. Without a program parameter it covers the active
// study program.
const summaryPath = "/api/metrics/summary"

// naiveLayout is how the server reads a naive local timestamp in a query.
const naiveLayout = "2006-01-02T15:04:05"

// periodID resolves the TimePeriod slot: the id the assistant resolved, else the spoken value
// matched against the synonyms, else today.
func (e *env) periodID() string {
	slot := e.req.Slots["TimePeriod"]
	if slices.Contains(texts.PeriodIDs, slot.ResolvedID) {
		return slot.ResolvedID
	}
	if id := e.t.PeriodID(slot.Value); id != "" {
		return id
	}
	return texts.PeriodToday
}

func (e *env) studyTime() ports.SkillResponse {
	id := e.periodID()
	label := e.t.PeriodLabel(id)

	hours, err := e.studiedHours(id)
	if err != nil {
		return e.failed(err)
	}
	// Rounded to the minute like the dashboard's label (StudyMetrics.FormatHoursMinutes).
	minutes := int(math.Round(hours * 60))
	if minutes <= 0 {
		return e.answer(e.t.StudyTimeNone(label))
	}
	return e.answer(e.t.StudyTime(label, e.t.Duration(minutes)))
}

// studiedHours returns the studied hours of a TimePeriod id.
func (e *env) studiedHours(id string) (float64, error) {
	switch id {
	case texts.PeriodThisWeek:
		return e.summaryHours(nil, "hours", "week")
	case texts.PeriodThisMonth:
		return e.summaryHours(nil, "hours", "month")
	case texts.PeriodLastWeek:
		// The last completed Monday to Sunday week, counted as of now.
		return e.summaryHours(nil, "weeklyReport", "hours")
	case texts.PeriodLastMonth:
		// The summary's month is the calendar month of its now; asked as of the last second of
		// the previous month, it is that month in full. The summary's own previous-month figure
		// (monthComparison) only covers the days up to today's day number.
		y, m, _ := e.now.Date()
		end := time.Date(y, m, 1, 0, 0, 0, 0, e.loc).Add(-time.Second)
		return e.summaryHours(url.Values{"now": {end.Format(naiveLayout)}}, "hours", "month")
	default:
		return e.studiedHoursToday()
	}
}

// summaryHours reads one number of the metrics summary at summary[group][field]. A summary
// without it is a failure: answering "not studied" for a missing figure would be wrong.
func (e *env) summaryHours(query url.Values, group, field string) (float64, error) {
	summary, err := getObject(e, summaryPath, query)
	if err != nil {
		return 0, err
	}
	g, _ := summary[group].(object)
	hours, ok := g[field].(float64)
	if !ok {
		return 0, errUnavailable
	}
	return hours, nil
}

// studiedHoursToday counts today's studied hours with the dashboard's rules, because the metrics
// summary has no figure for a single day: sessions that start today in the server's time zone,
// belong to a course of the active study program and count as studied, each with its full
// scheduled length.
func (e *env) studiedHoursToday() (float64, error) {
	query := url.Values{"days": {"1"}, "onlyCompleted": {"false"}}
	sessions, err := getObjects(e, "/api/sessions/history", query)
	if err != nil {
		return 0, err
	}

	type studied struct {
		course   any
		duration time.Duration
	}
	var today []studied
	y, m, d := e.now.Date()
	for _, s := range sessions {
		start, okStart := parseLocal(s["startTime"], e.loc)
		end, okEnd := parseLocal(s["endTime"], e.loc)
		if !okStart || !okEnd {
			continue
		}
		if sy, sm, sd := start.Date(); sy != y || sm != m || sd != d {
			continue
		}
		if truthy(s["isCompleted"]) || !end.After(e.now) {
			today = append(today, studied{s["courseId"], end.Sub(start)})
		}
	}
	if len(today) == 0 {
		return 0, nil // nothing to scope, so no need to ask for the courses
	}

	// Without a program parameter the server answers the active program's courses.
	courses, err := getObjects(e, "/api/courses", nil)
	if err != nil {
		return 0, err
	}
	active := map[string]bool{}
	for _, c := range courses {
		if k, ok := idKey(c["id"]); ok {
			active[k] = true
		}
	}
	var total time.Duration
	for _, s := range today {
		if k, ok := idKey(s.course); ok && active[k] {
			total += s.duration
		}
	}
	return total.Hours(), nil
}
