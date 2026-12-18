package studyatrium

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// The handlers: one per intent, each a port of the handler of the old skill.

func (e *env) test() ports.SkillResponse { return e.answer(e.t.TestOK) }

func (e *env) help() ports.SkillResponse {
	if !e.req.Linked {
		return e.unlinkedHelp()
	}
	return e.askWith(e.t.Help, e.t.HelpReprompt)
}

func (e *env) fallback() ports.SkillResponse {
	if !e.req.Linked {
		return e.unlinkedHelp()
	}
	return e.askWith(e.t.Fallback, e.t.HelpReprompt)
}

func (e *env) navigateHome() ports.SkillResponse {
	if !e.req.Linked {
		return e.unlinkedHelp()
	}
	return e.askWith(e.t.NavigateHome, e.t.AskReprompt)
}

// yes answers a "yes" to "Anything else?": the question what the user wants to know.
func (e *env) yes() ports.SkillResponse {
	if !e.req.Linked {
		return e.unlinkedHelp()
	}
	return e.askWith(e.t.AskReprompt, e.t.HelpReprompt)
}

func (e *env) stop() ports.SkillResponse {
	return ports.SkillResponse{Speech: e.t.Goodbye, EndSession: true}
}

// courses answers how many courses the user has in the current semester, as the app counts
// them: the metrics summary's currentSemester (the most common semester of the active
// program's selected, not completed courses, and that semester's active courses). A server
// without that field (before StudyAtrium's summary had it) only knows the program's whole
// module catalogue; the skill then says that number as what it is.
func (e *env) courses() ports.SkillResponse {
	summary, err := getObject(e, summaryPath, nil)
	if err != nil {
		return e.failed(err)
	}
	semester, present := summary["currentSemester"]
	if !present {
		return e.programModules()
	}
	if semester == nil {
		return e.answer(e.t.CoursesNoSemester)
	}
	s, _ := semester.(object)
	number, okNumber := truncate(s["number"])
	count, okCount := truncate(s["courseCount"])
	if !okNumber || !okCount || number <= 0 || count < 0 {
		return e.failed(errUnavailable)
	}
	if count == 0 {
		return e.answer(e.t.CoursesNoSemester)
	}
	return e.answer(e.t.CoursesInSemester(number, count))
}

// programModules answers the course question on a server whose summary has no current
// semester: the number of modules in the active program's catalogue. Archived courses (a
// server since 5.0.0 lists them with archivedAt set) are no longer modules the user takes.
func (e *env) programModules() ports.SkillResponse {
	all, err := getObjects(e, "/api/courses", nil)
	if err != nil {
		return e.failed(err)
	}
	courses := slices.DeleteFunc(slices.Clone(all), func(c object) bool { return truthy(c["archivedAt"]) })
	if len(courses) == 0 {
		return e.answer(e.t.CoursesNone)
	}
	return e.answer(e.t.ProgramModules(len(courses)))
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

func (e *env) recentSessions() ports.SkillResponse {
	sessions, err := getObjects(e, "/api/sessions/history", url.Values{"days": {"7"}})
	if err != nil {
		return e.failed(err)
	}
	if len(sessions) == 0 {
		return e.answer(e.t.RecentSessionsNone)
	}
	return e.answer(e.t.RecentSessions(len(sessions), strings.Join(recentCourseNames(sessions), ", ")))
}

// maxRecentNames is how many course names the recent sessions answer lists.
const maxRecentNames = 3

// recentCourseNames lists the distinct course names of the sessions in their order, at most
// maxRecentNames: a course studied in several sessions is named once.
func recentCourseNames(sessions []object) []string {
	var names []string
	for _, s := range sessions {
		if len(names) == maxRecentNames {
			break
		}
		if name := text(s["courseName"]); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// nextSession answers when the next study session starts. It asks /api/sessions, not the
// history endpoint (that one only looks backward from now and can never contain a scheduled
// session), for the first session from the next full second on: a session starts on a whole
// second, so that is exactly the sessions that start after now. A server before StudyAtrium's
// list limits ignores from= and limit= and sends every session; the loop below finds the next
// one in either answer, and a list too long for the bridge is errTooLarge, not "unreachable".
func (e *env) nextSession() ports.SkillResponse {
	from := e.now.Truncate(time.Second).Add(time.Second)
	query := url.Values{"from": {from.Format(naiveLayout)}, "limit": {"1"}}
	sessions, err := getObjects(e, "/api/sessions", query)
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
		if param != "" {
			params = url.Values{"program": {param}}
		}
		name = textOr(program, "name", query)
	}

	summary, err := getObject(e, summaryPath, params)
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
// number, or a numeric string): its id as text, or "" for a program without an id, which asks
// for no parameter at all (the account's active program). Every program has an id since
// StudyAtrium 5.0.0; only an older server lists its built-in program without one. program=0 is
// not an answer for it: since 5.0.0 that resolves to no program, and an empty summary.
func programParam(v any) (string, bool) {
	if v == nil {
		return "", true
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

// maxSearchTitles is how many note titles the search answer reads out.
const maxSearchTitles = 5

// searchNotes answers how many notes match and reads the titles of the best ones. It asks for
// those titles only (limit=, content=false) and the number of hits (X-Total-Count); a server
// before StudyAtrium's list limits sends every hit in full, which is then counted.
//
// Without the header, a reply of exactly maxSearchTitles hits may be a list the limit cut (the
// header dropped by a proxy) or an old server's whole list of that length: the skill then says
// "at least", which is true either way. Fewer hits than the limit, or more, are the whole list.
func (e *env) searchNotes() ports.SkillResponse {
	query := e.req.SlotValue("SearchQuery")
	if strings.TrimSpace(query) == "" {
		return e.ask(e.t.SearchNotesAsk)
	}
	params := url.Values{"q": {query}, "limit": {strconv.Itoa(maxSearchTitles)}, "content": {"false"}}
	p, err := getPage(e, "/api/notes/search", params)
	if err != nil {
		return e.failed(err)
	}
	if p.total == 0 {
		return e.answer(e.t.SearchNotesNone(query))
	}
	if len(p.items) == 0 {
		return e.failed(errUnavailable) // hits counted but none sent: nothing true to read out
	}
	titles := make([]string, 0, maxSearchTitles)
	for _, n := range p.items[:min(maxSearchTitles, len(p.items))] {
		titles = append(titles, textOr(n, "title", "-"))
	}
	if !p.counted && len(p.items) == maxSearchTitles {
		return e.answer(e.t.SearchNotesFoundAtLeast(p.total, query, strings.Join(titles, ", ")))
	}
	return e.answer(e.t.SearchNotesFound(p.total, query, strings.Join(titles, ", ")))
}

// notesOverview answers how many notes there are. limit=0 asks for the count alone
// (X-Total-Count and an empty list); a server before StudyAtrium's list limits ignores it and
// sends every note, which is then counted.
//
// An empty list without the header is ambiguous: an old server of an account without notes, or
// a new server whose header a proxy dropped. "No notes" would be wrong for the second, so the
// skill asks once more without parameters and counts that list (an answer over the size limit
// is the honest "too much data" answer).
func (e *env) notesOverview() ports.SkillResponse {
	p, err := getPage(e, "/api/notes", url.Values{"limit": {"0"}})
	if err != nil {
		return e.failed(err)
	}
	total := p.total
	if !p.counted && len(p.items) == 0 {
		all, err := getObjects(e, "/api/notes", nil)
		if err != nil {
			return e.failed(err)
		}
		total = len(all)
	}
	if total == 0 {
		return e.answer(e.t.NotesNone)
	}
	return e.answer(e.t.NotesOverview(total))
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
