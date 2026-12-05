package texts

import (
	"testing"
	"time"
)

func date(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, time.UTC)
}

func TestForPicksTheLanguage(t *testing.T) {
	tests := []struct {
		locale  string
		german  bool
		welcome string
	}{
		{"de-DE", true, german.Welcome},
		{"de-AT", true, german.Welcome},
		{"de", true, german.Welcome},
		{"DE-de", true, german.Welcome},
		{"en-US", false, english.Welcome},
		{"en-GB", false, english.Welcome}, // the old skill answered en-GB in German
		{"fr-FR", false, english.Welcome},
		{"", false, english.Welcome},
		{"den-XX", false, english.Welcome},
	}
	for _, tc := range tests {
		got := For(tc.locale)
		if got.german != tc.german || got.Welcome != tc.welcome {
			t.Errorf("For(%q): german=%v welcome=%q", tc.locale, got.german, got.Welcome)
		}
	}
}

func TestForDoesNotShareFormatStateBetweenCalls(t *testing.T) {
	gb, us := For("en-GB"), For("en-US")
	d := date(2026, 12, 2, 14, 0)
	if gb.FormatDate(d) != "2 December" || us.FormatDate(d) != "December 2" {
		t.Errorf("gb=%q us=%q", gb.FormatDate(d), us.FormatDate(d))
	}
}

func TestPluralizeAndDuration(t *testing.T) {
	de, en := For("de-DE"), For("en-US")
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"de 1", de.Pluralize(1, de.word.course), "1 Kurs"},
		{"de 2", de.Pluralize(2, de.word.course), "2 Kurse"},
		{"de 0", de.Pluralize(0, de.word.course), "0 Kurse"},
		{"en 1", en.Pluralize(1, en.word.course), "1 course"},
		{"en 2", en.Pluralize(2, en.word.course), "2 courses"},
		{"en 0", en.Pluralize(0, en.word.course), "0 courses"},
		{"de 45 min", de.Duration(45), "45 Minuten"},
		{"de 1 min", de.Duration(1), "1 Minute"},
		{"de 60", de.Duration(60), "1 Stunde"},
		{"de 120", de.Duration(120), "2 Stunden"},
		{"de 90", de.Duration(90), "1 Stunde und 30 Minuten"},
		{"de 61", de.Duration(61), "1 Stunde und 1 Minute"},
		{"en 45 min", en.Duration(45), "45 minutes"},
		{"en 1 min", en.Duration(1), "1 minute"},
		{"en 60", en.Duration(60), "1 hour"},
		{"en 120", en.Duration(120), "2 hours"},
		{"en 90", en.Duration(90), "1 hour and 30 minutes"},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestSentences(t *testing.T) {
	de, en := For("de-DE"), For("en-GB")
	tests := []struct{ name, got, want string }{
		{"de semester 1", de.CoursesInSemester(3, 1), "Im 3. Semester hast du 1 Kurs."},
		{"de semester 6", de.CoursesInSemester(3, 6), "Im 3. Semester hast du 6 Kurse."},
		{"en semester 1", en.CoursesInSemester(1, 1), "You have 1 course in semester 1."},
		{"en semester 6", en.CoursesInSemester(3, 6), "You have 6 courses in semester 3."},
		{"de modules", de.ProgramModules(30), "Dein Studiengang hat 30 Module."},
		{"de module", de.ProgramModules(1), "Dein Studiengang hat 1 Modul."},
		{"en modules", en.ProgramModules(30), "Your study program has 30 modules."},
		{"de study time past", de.StudyTimePast("gestern", "2 Stunden"), "Du hast gestern 2 Stunden gelernt."},
		{"de study time none past", de.StudyTimeNonePast("gestern"), "Du hast gestern nicht gelernt."},
		{"en study time past", en.StudyTimePast("yesterday", "2 hours"), "You studied 2 hours yesterday."},
		{"en study time none past", en.StudyTimeNonePast("last month"), "You didn't study last month."},
		{"de study time", de.StudyTime("heute", "45 Minuten"), "Du hast heute 45 Minuten gelernt."},
		{"de study time none", de.StudyTimeNone("heute"), "Du hast heute noch nicht gelernt."},
		{"en study time", en.StudyTime("last week", "2 hours"), "You've studied 2 hours last week."},
		{"en study time none", en.StudyTimeNone("today"), "You haven't studied today yet."},
		{"de recent", de.RecentSessions(2, "A, B"), "In den letzten sieben Tagen hattest du 2 Lernsessions, zuletzt in: A, B."},
		{"de recent nameless", de.RecentSessions(1, ""), "In den letzten sieben Tagen hattest du 1 Lernsession."},
		{"en recent", en.RecentSessions(2, "A, B"), "In the last seven days you've had 2 study sessions, most recently in: A, B."},
		{"en recent nameless", en.RecentSessions(1, ""), "In the last seven days you've had 1 study session."},
		{"de goals open 1", de.GoalsCount(2, 1), "Du hast 2 Lernziele in StudyAtrium, davon ist 1 noch offen."},
		{"de goals open 2", de.GoalsCount(3, 2), "Du hast 3 Lernziele in StudyAtrium, davon sind 2 noch offen."},
		{"de goals open 0", de.GoalsCount(1, 0), "Du hast 1 Lernziel in StudyAtrium, davon sind 0 noch offen."},
		{"en goals open 1", en.GoalsCount(2, 1), "You have 2 study goals in StudyAtrium, 1 of which is still open."},
		{"en goals open 2", en.GoalsCount(3, 2), "You have 3 study goals in StudyAtrium, 2 of which are still open."},
		{"de programs", de.ProgramsList(2, "A, B"), "Du hast 2 Studiengänge in StudyAtrium: A, B."},
		{"en programs", en.ProgramsList(1, "A"), "You have 1 study program in StudyAtrium: A."},
		{"de not found", de.ProgramNotFound("X"), "Ich konnte keinen Studiengang namens X finden."},
		{"en not found", en.ProgramNotFound("X"), "I couldn't find a study program named X."},
		{"de progress", de.ProgramProgress(15, 50, "Informatik"), "Du hast 15 von 50 ECTS in Informatik abgeschlossen."},
		{"de progress zero", de.ProgramProgressZero("Informatik"), "Für Informatik sind aktuell keine ECTS-Quoten hinterlegt."},
		{"en progress", en.ProgramProgress(15, 50, "Computer Science"), "You've completed 15 of 50 ECTS in Computer Science."},
		{"en progress zero", en.ProgramProgressZero("Computer Science"), "There are currently no ECTS quotas set up for Computer Science."},
		{"de search none", de.SearchNotesNone("Mathe"), "Ich habe keine Notizen zu Mathe gefunden."},
		{"de search found", de.SearchNotesFound(2, "Mathe", "Titel A, Titel B"), "Ich habe 2 Notizen zu Mathe gefunden, unter anderem: Titel A, Titel B."},
		{"en search none", en.SearchNotesNone("math"), "I couldn't find any notes about math."},
		{"en search found", en.SearchNotesFound(2, "math", "Title A, Title B"), "I found 2 notes about math, including: Title A, Title B."},
		{"de notes", de.NotesOverview(1), "Du hast insgesamt 1 Notiz in StudyAtrium."},
		{"en notes", en.NotesOverview(4), "You have 4 notes in total in StudyAtrium."},
		{"de note saved", de.NoteSaved, "Notiz gespeichert."},
		{"en note saved", en.NoteSaved, "Note saved."},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestDatesAndTimesPerLocale(t *testing.T) {
	d := date(2026, 12, 2, 14, 5)
	early := date(2026, 3, 1, 0, 30)
	tests := []struct {
		locale, date, time, numeric, earlyTime string
	}{
		{"de-DE", "2. Dezember", "14:05", "02.12.2026", "00:30"},
		{"de-AT", "2. Dezember", "14:05", "02.12.2026", "00:30"},
		{"en-GB", "2 December", "14:05", "02/12/2026", "00:30"},
		{"en-AU", "2 December", "14:05", "02/12/2026", "00:30"},
		{"en-US", "December 2", "2:05 PM", "12/02/2026", "12:30 AM"},
		{"en-CA", "December 2", "2:05 PM", "12/02/2026", "12:30 AM"},
	}
	for _, tc := range tests {
		tx := For(tc.locale)
		if got := tx.FormatDate(d); got != tc.date {
			t.Errorf("%s date = %q, want %q", tc.locale, got, tc.date)
		}
		if got := tx.FormatTime(d); got != tc.time {
			t.Errorf("%s time = %q, want %q", tc.locale, got, tc.time)
		}
		if got := tx.FormatTime(early); got != tc.earlyTime {
			t.Errorf("%s early time = %q, want %q", tc.locale, got, tc.earlyTime)
		}
		if got := tx.numericDate(d); got != tc.numeric {
			t.Errorf("%s numeric date = %q, want %q", tc.locale, got, tc.numeric)
		}
	}
	if got := For("de-DE").FormatDate(early); got != "1. März" {
		t.Errorf("German month with an umlaut = %q", got)
	}
}

func TestNextSessionAndNoteTitlePerLocale(t *testing.T) {
	d := date(2026, 8, 31, 14, 0)
	tests := []struct{ name, got, want string }{
		{"de", For("de-DE").NextSession(d, "Analysis"), "Deine nächste Lernsession ist am 31. August um 14:00 Uhr für Analysis."},
		{"de nameless", For("de-DE").NextSession(d, ""), "Deine nächste Lernsession ist am 31. August um 14:00 Uhr."},
		{"en-US", For("en-US").NextSession(d, "Analysis"), "Your next study session is on August 31 at 2:00 PM for Analysis."},
		{"en-GB", For("en-GB").NextSession(d, ""), "Your next study session is on 31 August at 14:00."},
		{"title de", For("de-DE").NoteTitle(d), "Alexa-Notiz vom 31.08.2026"},
		{"title en-US", For("en-US").NoteTitle(d), "Alexa note from 08/31/2026"},
		{"title en-GB", For("en-GB").NoteTitle(d), "Alexa note from 31/08/2026"},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestFormatDecimal(t *testing.T) {
	tests := []struct {
		locale string
		v      float64
		want   string
	}{
		{"de-DE", 1.5, "1,5"}, {"de-DE", 2, "2"}, {"de-DE", 0.25, "0,25"},
		{"en-US", 1.5, "1.5"}, {"en-GB", 2, "2"}, {"en-US", -0.5, "-0.5"},
	}
	for _, tc := range tests {
		if got := For(tc.locale).FormatDecimal(tc.v); got != tc.want {
			t.Errorf("%s FormatDecimal(%v) = %q, want %q", tc.locale, tc.v, got, tc.want)
		}
	}
}

func TestPeriods(t *testing.T) {
	de, en := For("de-DE"), For("en-GB")
	tests := []struct {
		name, got, want string
	}{
		// Longer phrases win: "letzte Woche" is not read as "Woche".
		{"de last week", de.PeriodID("letzte woche"), PeriodLastWeek},
		{"de last week synonym", de.PeriodID("in der letzten Woche"), PeriodLastWeek},
		{"de past week", de.PeriodID("vergangene Woche"), PeriodLastWeek},
		{"de this week", de.PeriodID("diese Woche"), PeriodThisWeek},
		{"de last month", de.PeriodID("Letzten Monat"), PeriodLastMonth},
		{"de last month alt", de.PeriodID("letzter monat"), PeriodLastMonth},
		{"de past month", de.PeriodID("vergangenen Monat"), PeriodLastMonth},
		{"de this month", de.PeriodID("diesen monat"), PeriodThisMonth},
		{"de today", de.PeriodID("heute"), PeriodToday},
		{"de yesterday", de.PeriodID("gestern"), PeriodYesterday},
		{"de day before yesterday is not yesterday", de.PeriodID("vorgestern"), ""},
		{"de nothing", de.PeriodID("morgen"), ""},
		{"de empty", de.PeriodID(""), ""},
		{"en last week", en.PeriodID("last week"), PeriodLastWeek},
		{"en previous week", en.PeriodID("in the previous week"), PeriodLastWeek},
		{"en this week", en.PeriodID("this week"), PeriodThisWeek},
		{"en current month", en.PeriodID("the current month"), PeriodThisMonth},
		{"en last month", en.PeriodID("last month"), PeriodLastMonth},
		{"en today", en.PeriodID("Today"), PeriodToday},
		{"en nothing", en.PeriodID("tomorrow"), ""},
		{"en yesterday", en.PeriodID("Yesterday"), PeriodYesterday},
		{"en day before yesterday is not yesterday", en.PeriodID("the day before yesterday"), ""},
		{"en label yesterday", en.PeriodLabel(PeriodYesterday), "yesterday"},
		{"de label today", de.PeriodLabel(PeriodToday), "heute"},
		{"de label last week", de.PeriodLabel(PeriodLastWeek), "letzte Woche"},
		{"de label this week", de.PeriodLabel(PeriodThisWeek), "diese Woche"},
		{"de label this month", de.PeriodLabel(PeriodThisMonth), "diesen Monat"},
		{"de label last month", de.PeriodLabel(PeriodLastMonth), "letzten Monat"},
		{"en label this week", en.PeriodLabel(PeriodThisWeek), "this week"},
		{"en label last month", en.PeriodLabel(PeriodLastMonth), "last month"},
		{"unknown id reads as today", en.PeriodLabel("bogus"), "today"},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	for _, tx := range []*Texts{de, en} {
		for _, id := range PeriodIDs {
			if _, ok := tx.periodLabels[id]; !ok {
				t.Errorf("no label for %s", id)
			}
		}
	}
}

func TestEveryTextIsSet(t *testing.T) {
	for _, locale := range []string{"de-DE", "en-US", "en-GB"} {
		tx := For(locale)
		fixed := map[string]string{
			"FollowupReprompt": tx.FollowupReprompt, "Welcome": tx.Welcome, "TestOK": tx.TestOK,
			"NotLinked": tx.NotLinked, "ExpiredLink": tx.ExpiredLink, "Unreachable": tx.Unreachable,
			"TooMuchData": tx.TooMuchData, "Forbidden": tx.Forbidden, "Unavailable": tx.Unavailable, "CoursesNone": tx.CoursesNone,
			"TimerNotRunning": tx.TimerNotRunning, "TimerBreak": tx.TimerBreak, "TimerRunning": tx.TimerRunning,
			"RecentSessionsNone": tx.RecentSessionsNone, "NextSessionNone": tx.NextSessionNone,
			"GoalsNone": tx.GoalsNone, "ProgramsNone": tx.ProgramsNone,
			"SearchNotesAsk": tx.SearchNotesAsk, "NotesNone": tx.NotesNone, "CreateNoteAsk": tx.CreateNoteAsk,
			"NoteSaved": tx.NoteSaved, "Help": tx.Help, "Fallback": tx.Fallback, "NavigateHome": tx.NavigateHome,
			"Goodbye": tx.Goodbye, "AskReprompt": tx.AskReprompt, "HelpReprompt": tx.HelpReprompt,
			"HelpUnlinked": tx.HelpUnlinked, "StudyTimeUnknownPeriod": tx.StudyTimeUnknownPeriod,
			"CoursesNoSemester": tx.CoursesNoSemester,
		}
		for name, v := range fixed {
			if v == "" {
				t.Errorf("%s: %s is empty", locale, name)
			}
		}
	}
}
