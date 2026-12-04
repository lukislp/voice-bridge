package studyatrium

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

// The handlers: one per intent, each a port of the handler of the old skill.

func (e *env) test() ports.SkillResponse { return e.answer(e.t.TestOK) }

func (e *env) help() ports.SkillResponse { return e.ask(e.t.Help) }

func (e *env) fallback() ports.SkillResponse { return e.ask(e.t.Fallback) }

func (e *env) navigateHome() ports.SkillResponse { return e.ask(e.t.NavigateHome) }

func (e *env) stop() ports.SkillResponse {
	return ports.SkillResponse{Speech: e.t.Goodbye, EndSession: true}
}

func (e *env) courses() ports.SkillResponse {
	courses, err := getObjects(e, "/api/courses", nil)
	if err != nil {
		return e.failed(err)
	}
	if len(courses) == 0 {
		return e.answer(e.t.CoursesNone)
	}
	return e.answer(e.t.CoursesCount(len(courses)))
}

func (e *env) timerStatus() ports.SkillResponse {
	state, err := getObject(e, "/api/timerstate", nil)
	if err != nil {
		return e.failed(err)
	}
	switch {
	case !truthy(state["isRunning"]):
		return e.answer(e.t.TimerNotRunning)
	case truthy(state["isBreak"]):
		return e.answer(e.t.TimerBreak)
	}
	return e.answer(e.t.TimerRunning)
}

// period is a rolling window of whole days back from now: sessions are fetched for FetchDays
// days and counted when they started between EndDaysAgo+1 days ago and StartDaysAgo days ago.
type period struct{ fetchDays, startDaysAgo, endDaysAgo int }

var periods = map[string]period{
	texts.PeriodToday:     {1, 0, 0},
	texts.PeriodThisWeek:  {7, 0, 6},
	texts.PeriodLastWeek:  {14, 7, 13},
	texts.PeriodThisMonth: {30, 0, 29},
	texts.PeriodLastMonth: {60, 30, 59},
}

// periodID resolves the TimePeriod slot: the id the assistant resolved, else the spoken value
// matched against the synonyms, else today.
func (e *env) periodID() string {
	slot := e.req.Slots["TimePeriod"]
	if _, ok := periods[slot.ResolvedID]; ok {
		return slot.ResolvedID
	}
	if id := e.t.PeriodID(slot.Value); id != "" {
		return id
	}
	return texts.PeriodToday
}

func (e *env) studyTime() ports.SkillResponse {
	id := e.periodID()
	p := periods[id]
	label := e.t.PeriodLabel(id)

	query := url.Values{"days": {strconv.Itoa(p.fetchDays)}, "onlyCompleted": {"false"}}
	sessions, err := getObjects(e, "/api/sessions/history", query)
	if err != nil {
		return e.failed(err)
	}

	from := e.now.AddDate(0, 0, -(p.endDaysAgo + 1))
	to := e.now.AddDate(0, 0, -p.startDaysAgo)
	var inWindow []object
	for _, s := range sessions {
		if start, ok := parseLocal(s["startTime"], e.loc); ok && !start.Before(from) && !start.After(to) {
			inWindow = append(inWindow, s)
		}
	}
	minutes := e.elapsedMinutes(inWindow)
	if minutes == 0 {
		return e.answer(e.t.StudyTimeNone(label))
	}
	return e.answer(e.t.StudyTime(label, e.t.Duration(minutes)))
}

// elapsedMinutes sums the whole minutes of the sessions that have passed. The end of a session
// is clamped to now: one fetched with onlyCompleted=false can end in the future (running, or
// blocked out in advance), and its full scheduled length would count study time that has not
// happened yet. A running session and one that is merely planned cannot be told apart from the
// session data, which no clamp can fix.
func (e *env) elapsedMinutes(sessions []object) int {
	var seconds float64
	for _, s := range sessions {
		start, okStart := parseLocal(s["startTime"], e.loc)
		end, okEnd := parseLocal(s["endTime"], e.loc)
		if !okStart || !okEnd {
			continue
		}
		if end.After(e.now) {
			end = e.now
		}
		if d := end.Sub(start).Seconds(); d > 0 {
			seconds += d
		}
	}
	return int(seconds) / 60
}

func (e *env) recentSessions() ports.SkillResponse {
	sessions, err := getObjects(e, "/api/sessions/history", url.Values{"days": {"7"}})
	if err != nil {
		return e.failed(err)
	}
	if len(sessions) == 0 {
		return e.answer(e.t.RecentSessionsNone)
	}
	var names []string
	for _, s := range sessions[:min(5, len(sessions))] {
		if truthy(s["courseName"]) {
			names = append(names, text(s["courseName"]))
		}
	}
	return e.answer(e.t.RecentSessions(len(sessions), strings.Join(names, ", ")))
}

func (e *env) nextSession() ports.SkillResponse {
	// /api/sessions, not the history endpoint: that one only looks backward from now and can
	// never contain a scheduled session.
	sessions, err := getObjects(e, "/api/sessions", nil)
	if err != nil {
		return e.failed(err)
	}
	var (
		found  bool
		next   time.Time
		course string
	)
	for _, s := range sessions {
		start, ok := parseLocal(s["startTime"], e.loc)
		if !ok || !start.After(e.now) {
			continue
		}
		if !found || start.Before(next) {
			found, next, course = true, start, ""
			if truthy(s["courseName"]) {
				course = text(s["courseName"])
			}
		}
	}
	if !found {
		return e.answer(e.t.NextSessionNone)
	}
	return e.answer(e.t.NextSession(next, course))
}

func (e *env) courseGoals() ports.SkillResponse {
	goals, err := getObjects(e, "/api/coursegoals", nil)
	if err != nil {
		return e.failed(err)
	}
	if len(goals) == 0 {
		return e.answer(e.t.GoalsNone)
	}
	open := 0
	for _, g := range goals {
		if !truthy(g["completedAt"]) {
			open++
		}
	}
	return e.answer(e.t.GoalsCount(len(goals), open))
}

func (e *env) studyPrograms() ports.SkillResponse {
	programs, err := getObjects(e, "/api/studyprograms", nil)
	if err != nil {
		return e.failed(err)
	}
	if len(programs) == 0 {
		return e.answer(e.t.ProgramsNone)
	}
	names := make([]string, len(programs))
	for i, p := range programs {
		names[i] = textOr(p, "name", "-")
	}
	return e.answer(e.t.ProgramsList(len(programs), strings.Join(names, ", ")))
}

// programProgress answers the ECTS progress of a study program from the server's metrics
// summary, which computes it for every program the way the app shows it. Without a program
// name it answers for the active program (the summary without a program parameter); with one,
// it finds the program in the list first, and takes the only program when there is just one.
func (e *env) programProgress() ports.SkillResponse {
	query := strings.TrimSpace(e.req.SlotValue("ProgramName"))
	var (
		params url.Values // none: the active program
		name   string     // the spoken fallback when the summary names no program
	)
	if query != "" {
		programs, err := getObjects(e, "/api/studyprograms", nil)
		if err != nil {
			return e.failed(err)
		}
		var program object
		switch {
		case len(programs) == 0:
			return e.answer(e.t.ProgramsNone)
		case len(programs) == 1:
			program = programs[0]
		default:
			program = findProgramByName(programs, query)
		}
		if program == nil {
			return e.answer(e.t.ProgramNotFound(query))
		}
		param, ok := programParam(program["id"])
		if !ok {
			return e.failed(errUnavailable)
		}
		params, name = url.Values{"program": {param}}, textOr(program, "name", query)
	}

	summary, err := getObject(e, "/api/metrics/summary", params)
	if err != nil {
		return e.failed(err)
	}
	if p, _ := summary["program"].(object); truthy(p["name"]) {
		name = text(p["name"])
	}
	if name == "" {
		return e.failed(errUnavailable) // the summary always names its program
	}
	ects, _ := summary["ects"].(object)
	completed, _ := truncate(ects["earned"])
	total, _ := truncate(ects["total"])

	if total == 0 {
		return e.answer(e.t.ProgramProgressZero(name))
	}
	return e.answer(e.t.ProgramProgress(completed, total, name))
}

// programParam is the summary's program parameter for a program id from the server's JSON (a
// number, or a numeric string): its id, or "0" for the built-in program, which has no id and
// which program=0 resolves on the server whichever program is active.
func programParam(v any) (string, bool) {
	if v == nil {
		return "0", true
	}
	id, ok := truncate(v)
	if s, isString := v.(string); isString {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		id, ok = n, err == nil
	}
	if !ok || id <= 0 {
		return "", false
	}
	return strconv.Itoa(id), true
}

func (e *env) searchNotes() ports.SkillResponse {
	query := e.req.SlotValue("SearchQuery")
	if strings.TrimSpace(query) == "" {
		return e.ask(e.t.SearchNotesAsk)
	}
	notes, err := getObjects(e, "/api/notes/search", url.Values{"q": {query}})
	if err != nil {
		return e.failed(err)
	}
	if len(notes) == 0 {
		return e.answer(e.t.SearchNotesNone(query))
	}
	titles := make([]string, 0, 5)
	for _, n := range notes[:min(5, len(notes))] {
		titles = append(titles, textOr(n, "title", "-"))
	}
	return e.answer(e.t.SearchNotesFound(len(notes), query, strings.Join(titles, ", ")))
}

func (e *env) notesOverview() ports.SkillResponse {
	notes, err := getObjects(e, "/api/notes", nil)
	if err != nil {
		return e.failed(err)
	}
	if len(notes) == 0 {
		return e.answer(e.t.NotesNone)
	}
	return e.answer(e.t.NotesOverview(len(notes)))
}

// createNote is the skill's only write.
func (e *env) createNote() ports.SkillResponse {
	content := e.req.SlotValue("NoteContent")
	if strings.TrimSpace(content) == "" {
		return e.ask(e.t.CreateNoteAsk)
	}
	body, err := json.Marshal(object{"title": e.t.NoteTitle(e.now), "content": content})
	if err != nil {
		return e.failed(errUnavailable)
	}
	if e.ctx.Err() != nil {
		return e.failed(errUnavailable)
	}
	rep, err := e.server.Post(e.ctx, "/api/notes", body)
	if err := classify(rep, err); err != nil {
		return e.failed(err)
	}
	return e.answer(e.t.NoteSaved)
}
