package studyatrium

import (
	"math"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

// Study time is the number the app's dashboard shows: calendar periods in the server's time
// zone (the week starts on Monday), only the courses of the active study program, and a session
// counts as studied once the timer completed it or its scheduled end has passed (StudyMetrics.
// IsStudied on the server). Every period comes from the server's metrics summary, which computes
// these numbers in one place. Only a server whose summary has no hours.today (before StudyAtrium
// added it) has the day counted here, with the same rules.

// summaryPath is the server's metrics summary. Without a program parameter it covers the active
// study program.
const summaryPath = "/api/metrics/summary"

// naiveLayout is how the server reads a naive local timestamp in a query.
const naiveLayout = "2006-01-02T15:04:05"

// periodID resolves the TimePeriod slot: the id the assistant resolved, else the spoken value
// matched against the synonyms, else today when nothing was said. ok is false when a period was
// said that the skill does not answer ("vorgestern"): answering it as today would be wrong.
func (e *env) periodID() (id string, ok bool) {
	slot := e.req.Slots["TimePeriod"]
	if slices.Contains(texts.PeriodIDs, slot.ResolvedID) {
		return slot.ResolvedID, true
	}
	if id := e.t.PeriodID(slot.Value); id != "" {
		return id, true
	}
	if slot.Value != "" {
		return "", false
	}
	return texts.PeriodToday, true
}

func (e *env) studyTime() ports.SkillResponse {
	id, ok := e.periodID()
	if !ok {
		return e.answer(e.t.StudyTimeUnknownPeriod)
	}
	label := e.t.PeriodLabel(id)

	hours, err := e.studiedHours(id)
	if err != nil {
		return e.failed(err)
	}
	// Rounded to the minute like the dashboard's label (StudyMetrics.FormatHoursMinutes).
	minutes := int(math.Round(hours * 60))
	past := texts.PeriodIsPast(id)
	switch {
	case minutes <= 0 && past:
		return e.answer(e.t.StudyTimeNonePast(label))
	case minutes <= 0:
		return e.answer(e.t.StudyTimeNone(label))
	case past:
		return e.answer(e.t.StudyTimePast(label, e.t.Duration(minutes)))
	}
	return e.answer(e.t.StudyTime(label, e.t.Duration(minutes)))
}

// studiedHours returns the studied hours of a TimePeriod id.
func (e *env) studiedHours(id string) (float64, error) {
	y, m, d := e.now.Date()
	switch id {
	case texts.PeriodThisWeek:
		return e.summaryHours(nil, "hours", "week")
	case texts.PeriodThisMonth:
		return e.summaryHours(nil, "hours", "month")
	case texts.PeriodLastWeek:
		// The last completed Monday to Sunday week, counted as of now.
		return e.summaryHours(nil, "weeklyReport", "hours")
	case texts.PeriodLastMonth:
		// The summary's month is the calendar month of its now, so asked as of the last second
		// of the previous month it covers that month. From the StudyAtrium release with
		// lukislp/studyatrium#711 the month ends there for an explicit now; an older server also
		// counts sessions of the current month that the timer completed. The summary's own
		// previous-month figure (monthComparison) is no way out: it only covers the days up to
		// today's day number.
		end := time.Date(y, m, 1, 0, 0, 0, 0, e.loc).Add(-time.Second)
		return e.summaryHours(atTime(end), "hours", "month")
	case texts.PeriodYesterday:
		// The summary's day is the day of its now: asked as of yesterday's last second, it is
		// yesterday.
		end := time.Date(y, m, d, 0, 0, 0, 0, e.loc).Add(-time.Second)
		return e.studiedHoursOn(end)
	default:
		return e.studiedHoursOn(e.now)
	}
}

// atTime is the summary query for an explicit now.
func atTime(t time.Time) url.Values { return url.Values{"now": {t.Format(naiveLayout)}} }

// summaryNumber reads summary[group][field]; present is false when the summary has no such
// number.
func (e *env) summaryNumber(query url.Values, group, field string) (v float64, present bool, err error) {
	summary, err := getObject(e, summaryPath, query)
	if err != nil {
		return 0, false, err
	}
	g, _ := summary[group].(object)
	v, present = g[field].(float64)
	return v, present, nil
}

// summaryHours reads one number of the metrics summary. A summary without it is a failure:
// answering "not studied" for a missing figure would be wrong.
func (e *env) summaryHours(query url.Values, group, field string) (float64, error) {
	hours, present, err := e.summaryNumber(query, group, field)
	if err != nil {
		return 0, err
	}
	if !present {
		return 0, errUnavailable
	}
	return hours, nil
}

// studiedHoursOn returns the studied hours of the day of asOf, counted as of asOf (now for
// today, the day's last second for a past day): the summary's hours.today, or, from a server
// without it, counted here.
func (e *env) studiedHoursOn(asOf time.Time) (float64, error) {
	var query url.Values
	if asOf.Before(e.now) {
		query = atTime(asOf)
	}
	hours, present, err := e.summaryNumber(query, "hours", "today")
	if err != nil || present {
		return hours, err
	}
	return e.countStudiedHoursOn(asOf)
}

// countStudiedHoursOn counts the studied hours of the day of asOf with the dashboard's rules,
// for a server whose summary has no hours.today: sessions that start on that day in the server's
// time zone, belong to a course of the active study program and count as studied as of asOf,
// each with its full scheduled length.
func (e *env) countStudiedHoursOn(asOf time.Time) (float64, error) {
	// The history reaches back whole days from now: one day for today, two for yesterday.
	y, m, d := asOf.Date()
	ny, nm, nd := e.now.Date()
	daysBack := int(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC).Sub(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	query := url.Values{"days": {strconv.Itoa(daysBack + 1)}, "onlyCompleted": {"false"}}
	sessions, err := getObjects(e, "/api/sessions/history", query)
	if err != nil {
		return 0, err
	}

	type studied struct {
		course   any
		duration time.Duration
	}
	var onDay []studied
	for _, s := range sessions {
		start, okStart := parseLocal(s["startTime"], e.loc)
		end, okEnd := parseLocal(s["endTime"], e.loc)
		if !okStart || !okEnd {
			continue
		}
		if sy, sm, sd := start.Date(); sy != y || sm != m || sd != d {
			continue
		}
		if truthy(s["isCompleted"]) || !end.After(asOf) {
			onDay = append(onDay, studied{s["courseId"], end.Sub(start)})
		}
	}
	if len(onDay) == 0 {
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
	for _, s := range onDay {
		if k, ok := idKey(s.course); ok && active[k] {
			total += s.duration
		}
	}
	return total.Hours(), nil
}
