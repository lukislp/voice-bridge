// Package texts holds every user-facing text of the StudyAtrium skill in German and English,
// with date, time and number formatting for the full locale.
//
// The skill's logic is language independent; only the text differs. A locale is one of the
// profile's supported ones ("de-DE", "en-US", "en-GB"); For picks German for every "de-*"
// locale and English for everything else, and formats dates and times as the locale's
// speakers say them (en-GB "2 December" and 24 hour time, en-US "December 2" and 12 hour time,
// German "2. Dezember" and "14:00 Uhr").
package texts

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The ids of the TimePeriod slot type. They are the ids of the values in every interaction
// model (skill-package/interactionModels/custom/*.json).
const (
	PeriodToday     = "today"
	PeriodThisWeek  = "this_week"
	PeriodLastWeek  = "last_week"
	PeriodThisMonth = "this_month"
	PeriodLastMonth = "last_month"
)

// PeriodIDs lists every TimePeriod id.
var PeriodIDs = []string{PeriodToday, PeriodThisWeek, PeriodLastWeek, PeriodThisMonth, PeriodLastMonth}

// keyword maps a spoken phrase (lower case) to a period id.
type keyword struct{ phrase, id string }

// Texts is the text set of one locale. The exported string fields are fixed texts; the
// methods build texts around a runtime value. Obtain one with For; do not modify it.
type Texts struct {
	// FollowupReprompt is appended to an answer and used as its reprompt.
	FollowupReprompt string
	// Welcome opens the skill.
	Welcome string
	// TestOK answers TestIntent.
	TestOK string
	// NotLinked is spoken with the account-linking card when no link exists.
	NotLinked string
	// ExpiredLink is spoken when the server rejected the link (401).
	ExpiredLink string
	// Unreachable is spoken when the server failed or could not be reached.
	Unreachable string
	// Forbidden is spoken when the server refused a scope (403).
	Forbidden string
	// Unavailable is spoken when the bridge itself cannot serve the request.
	Unavailable string

	CoursesNone        string
	TimerNotRunning    string
	TimerBreak         string
	TimerRunning       string
	RecentSessionsNone string
	NextSessionNone    string
	GoalsNone          string
	ProgramsNone       string
	ProgramProgressAsk string
	SearchNotesAsk     string
	NotesNone          string
	CreateNoteAsk      string
	NoteSaved          string
	Help               string
	Fallback           string
	NavigateHome       string
	Goodbye            string

	german   bool
	dayFirst bool // dates read "2 December" rather than "December 2"
	hour24   bool

	word struct{ course, hour, minute, session, goal, program, note [2]string }

	durationAnd       string
	coursesCount      string
	studyTimeNone     string
	studyTime         string
	recentPrefix      string
	recentNames       string
	nextSession       string
	nextSessionName   string
	goalsCount        string
	verbOne, verbMany string
	programsList      string
	programNotFound   string
	progressZero      string
	progress          string
	searchNone        string
	searchFound       string
	notesOverview     string
	noteTitle         string

	periodLabels   map[string]string
	periodKeywords []keyword
}

// dayFirstEnglish lists the English locales that write the day before the month.
var dayFirstEnglish = map[string]bool{
	"en-GB": true, "en-AU": true, "en-IN": true, "en-NZ": true, "en-IE": true, "en-ZA": true,
}

// For returns the texts of a locale: German for "de-*", English otherwise.
func For(locale string) *Texts {
	t := english
	if l := strings.ToLower(locale); l == "de" || strings.HasPrefix(l, "de-") {
		t = german
	} else {
		t.dayFirst = dayFirstEnglish[locale]
		t.hour24 = t.dayFirst
	}
	return &t
}

// Pluralize returns "<count> <singular|plural>".
func (t *Texts) Pluralize(count int, forms [2]string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, forms[0])
	}
	return fmt.Sprintf("%d %s", count, forms[1])
}

// Duration speaks a number of minutes as minutes, hours, or hours and minutes.
func (t *Texts) Duration(totalMinutes int) string {
	if totalMinutes < 60 {
		return t.Pluralize(totalMinutes, t.word.minute)
	}
	hours, minutes := totalMinutes/60, totalMinutes%60
	if minutes == 0 {
		return t.Pluralize(hours, t.word.hour)
	}
	return fmt.Sprintf(t.durationAnd, t.Pluralize(hours, t.word.hour), t.Pluralize(minutes, t.word.minute))
}

// CoursesCount answers how many courses the user has.
func (t *Texts) CoursesCount(n int) string {
	return fmt.Sprintf(t.coursesCount, t.Pluralize(n, t.word.course))
}

// StudyTimeNone answers a period without study time. label comes from PeriodLabel.
func (t *Texts) StudyTimeNone(label string) string { return fmt.Sprintf(t.studyTimeNone, label) }

// StudyTime answers the study time of a period. duration comes from Duration.
func (t *Texts) StudyTime(label, duration string) string {
	return fmt.Sprintf(t.studyTime, label, duration)
}

// RecentSessions answers the number of recent sessions and, when names is not empty, where.
func (t *Texts) RecentSessions(count int, names string) string {
	speech := fmt.Sprintf(t.recentPrefix, t.Pluralize(count, t.word.session))
	if names == "" {
		return speech + "."
	}
	return speech + fmt.Sprintf(t.recentNames, names)
}

// NextSession answers when the next session starts, optionally for a course. start is read
// in its own time zone.
func (t *Texts) NextSession(start time.Time, course string) string {
	speech := fmt.Sprintf(t.nextSession, t.FormatDate(start), t.FormatTime(start))
	if course == "" {
		return speech + "."
	}
	return speech + fmt.Sprintf(t.nextSessionName, course)
}

// GoalsCount answers the number of goals and how many are open.
func (t *Texts) GoalsCount(count, open int) string {
	verb := t.verbMany
	if open == 1 {
		verb = t.verbOne
	}
	return fmt.Sprintf(t.goalsCount, t.Pluralize(count, t.word.goal), open, verb)
}

// ProgramsList answers the study programs by name.
func (t *Texts) ProgramsList(count int, names string) string {
	return fmt.Sprintf(t.programsList, t.Pluralize(count, t.word.program), names)
}

// ProgramNotFound answers a program name that matched nothing.
func (t *Texts) ProgramNotFound(query string) string { return fmt.Sprintf(t.programNotFound, query) }

// ProgramProgressZero answers a program without ECTS quotas.
func (t *Texts) ProgramProgressZero(name string) string { return fmt.Sprintf(t.progressZero, name) }

// ProgramProgress answers the completed ECTS of a program.
func (t *Texts) ProgramProgress(completed, total int, name string) string {
	return fmt.Sprintf(t.progress, completed, total, name)
}

// SearchNotesNone answers a note search without hits.
func (t *Texts) SearchNotesNone(query string) string { return fmt.Sprintf(t.searchNone, query) }

// SearchNotesFound answers a note search with hits; titles lists some of them.
func (t *Texts) SearchNotesFound(count int, query, titles string) string {
	return fmt.Sprintf(t.searchFound, t.Pluralize(count, t.word.note), query, titles)
}

// NotesOverview answers the total number of notes.
func (t *Texts) NotesOverview(count int) string {
	return fmt.Sprintf(t.notesOverview, t.Pluralize(count, t.word.note))
}

// NoteTitle is the title of a note created by voice on the day of now.
func (t *Texts) NoteTitle(now time.Time) string { return fmt.Sprintf(t.noteTitle, t.numericDate(now)) }

// PeriodLabel is the spoken label of a TimePeriod id; an unknown id reads as today.
func (t *Texts) PeriodLabel(id string) string {
	if l, ok := t.periodLabels[id]; ok {
		return l
	}
	return t.periodLabels[PeriodToday]
}

// PeriodID returns the TimePeriod id for a spoken phrase by keyword (the synonyms of the
// interaction model), or "" when none matches. Longer phrases are tried first, so "last week"
// is never read as "week".
func (t *Texts) PeriodID(spoken string) string {
	spoken = strings.ToLower(spoken)
	for _, k := range t.periodKeywords {
		if strings.Contains(spoken, k.phrase) {
			return k.id
		}
	}
	return ""
}

// FormatDate formats the day of d as it is said in the locale: "2. Dezember", "2 December",
// "December 2".
func (t *Texts) FormatDate(d time.Time) string {
	switch {
	case t.german:
		return fmt.Sprintf("%d. %s", d.Day(), germanMonths[d.Month()-1])
	case t.dayFirst:
		return fmt.Sprintf("%d %s", d.Day(), d.Month())
	default:
		return fmt.Sprintf("%s %d", d.Month(), d.Day())
	}
}

// FormatTime formats the time of day of d: "14:00" in German and 24 hour locales, "2:00 PM"
// otherwise.
func (t *Texts) FormatTime(d time.Time) string {
	if t.german || t.hour24 {
		return d.Format("15:04")
	}
	return d.Format("3:04 PM")
}

// FormatDecimal formats a number with the locale's decimal separator, without trailing zeros:
// "1,5" in German, "1.5" in English.
func (t *Texts) FormatDecimal(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if t.german {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// numericDate formats a day as digits in the locale's order.
func (t *Texts) numericDate(d time.Time) string {
	switch {
	case t.german:
		return d.Format("02.01.2006")
	case t.dayFirst:
		return d.Format("02/01/2006")
	default:
		return d.Format("01/02/2006")
	}
}

var germanMonths = [12]string{
	"Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember",
}
