package texts

// german is the German text set; the formats are those of de-DE.
var german = func() Texts {
	t := Texts{
		FollowupReprompt: "Sonst noch etwas?",
		Welcome:          "Willkommen bei Study Atrium. Sag zum Testen einfach: sag hallo.",
		TestOK:           "Verbindung funktioniert. Study Atrium ist bereit.",
		NotLinked: "Dafür muss dein StudyAtrium-Konto erst verknüpft werden. " +
			"Ich habe dir dazu einen Link in der Alexa-App geschickt.",
		ExpiredLink: "Deine Verknüpfung ist abgelaufen. Bitte verbinde dein StudyAtrium-Konto " +
			"in der Alexa-App erneut.",
		Unreachable: "StudyAtrium konnte gerade nicht erreicht werden. Versuch es später noch mal.",
		Forbidden: "Dem Skill fehlt eine Berechtigung auf deinem Server. " +
			"Bitte prüfe die Berechtigungen des Skills in deinem StudyAtrium.",
		Unavailable:        "Study Atrium ist gerade nicht verfügbar. Bitte versuch es später noch mal.",
		CoursesNone:        "Du hast aktuell keine Kurse in StudyAtrium angelegt.",
		TimerNotRunning:    "Gerade läuft kein Fokus-Timer.",
		TimerBreak:         "Dein Fokus-Timer läuft, du bist gerade in einer Pause.",
		TimerRunning:       "Dein Fokus-Timer läuft gerade.",
		RecentSessionsNone: "Du hast in den letzten sieben Tagen keine Lernsessions gehabt.",
		NextSessionNone:    "Du hast aktuell keine geplante Lernsession in StudyAtrium.",
		GoalsNone:          "Du hast aktuell keine Lernziele in StudyAtrium angelegt.",
		ProgramsNone:       "Du hast aktuell keinen Studiengang in StudyAtrium angelegt.",
		ProgramProgressAsk: "Für welchen Studiengang möchtest du den Fortschritt wissen?",
		SearchNotesAsk:     "Wonach genau soll ich in deinen Notizen suchen?",
		NotesNone:          "Du hast aktuell keine Notizen in StudyAtrium.",
		CreateNoteAsk:      "Was soll ich mir für dich notieren?",
		NoteSaved:          "Notiz gespeichert.",
		Help: "Du kannst mich zum Beispiel fragen: wie viele Kurse habe ich, " +
			"läuft mein Fokus-Timer, wie lange habe ich heute gelernt, " +
			"was sind meine Lernziele, oder erstelle eine Notiz.",
		Fallback: "Das habe ich nicht verstanden. Sag zum Beispiel: wie viele Kurse habe ich.",
		NavigateHome: "Du bist bereits bei Study Atrium. Frag mich einfach etwas, zum Beispiel wie viele " +
			"Kurse du hast.",
		Goodbye: "Bis bald.",

		german: true, hour24: true,

		durationAnd:     "%s und %s",
		coursesCount:    "Du hast aktuell %s in StudyAtrium.",
		studyTimeNone:   "Du hast %s noch nicht gelernt.",
		studyTime:       "Du hast %s %s gelernt.",
		recentPrefix:    "In den letzten sieben Tagen hattest du %s",
		recentNames:     ", zuletzt in: %s.",
		nextSession:     "Deine nächste Lernsession ist am %s um %s Uhr",
		nextSessionName: " für %s.",
		goalsCount:      "Du hast %[1]s in StudyAtrium, davon %[3]s %[2]d noch offen.",
		verbOne:         "ist",
		verbMany:        "sind",
		programsList:    "Du hast %s in StudyAtrium: %s.",
		programNotFound: "Ich konnte keinen Studiengang namens %s finden.",
		progressZero:    "Für %s sind aktuell keine ECTS-Quoten hinterlegt.",
		progress:        "Du hast %d von %d ECTS in %s abgeschlossen.",
		searchNone:      "Ich habe keine Notizen zu %s gefunden.",
		searchFound:     "Ich habe %s zu %s gefunden, unter anderem: %s.",
		notesOverview:   "Du hast insgesamt %s in StudyAtrium.",
		noteTitle:       "Alexa-Notiz vom %s",

		periodLabels: map[string]string{
			PeriodToday:     "heute",
			PeriodThisWeek:  "diese Woche",
			PeriodLastWeek:  "letzte Woche",
			PeriodThisMonth: "diesen Monat",
			PeriodLastMonth: "letzten Monat",
		},
		periodKeywords: []keyword{
			{"letzten monat", PeriodLastMonth},
			{"letzter monat", PeriodLastMonth},
			{"vergangenen monat", PeriodLastMonth},
			{"monat", PeriodThisMonth},
			{"letzte woche", PeriodLastWeek},
			{"letzten woche", PeriodLastWeek},
			{"vergangene woche", PeriodLastWeek},
			{"woche", PeriodThisWeek},
			{"heute", PeriodToday},
		},
	}
	t.word.course = [2]string{"Kurs", "Kurse"}
	t.word.hour = [2]string{"Stunde", "Stunden"}
	t.word.minute = [2]string{"Minute", "Minuten"}
	t.word.session = [2]string{"Lernsession", "Lernsessions"}
	t.word.goal = [2]string{"Lernziel", "Lernziele"}
	t.word.program = [2]string{"Studiengang", "Studiengänge"}
	t.word.note = [2]string{"Notiz", "Notizen"}
	return t
}()
