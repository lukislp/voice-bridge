package texts

// english is the English text set; For adjusts the date and time format per locale.
var english = func() Texts {
	t := Texts{
		FollowupReprompt: "Anything else?",
		Welcome:          "Welcome to Study Atrium. To test the connection, just say: say hello.",
		TestOK:           "Connection is working. Study Atrium is ready.",
		NotLinked:        "You need to link your StudyAtrium account first. I've sent a link to the Alexa app.",
		ExpiredLink: "Your account link has expired. " +
			"Please link your StudyAtrium account again in the Alexa app.",
		Unreachable: "StudyAtrium couldn't be reached right now. Please try again later.",
		Forbidden: "The skill is missing a permission on your server. " +
			"Please check the skill's permissions in your StudyAtrium.",
		Unavailable:        "Study Atrium isn't available right now. Please try again later.",
		CoursesNone:        "You don't have any courses set up in StudyAtrium yet.",
		TimerNotRunning:    "Your focus timer isn't running right now.",
		TimerBreak:         "Your focus timer is running, you're currently on a break.",
		TimerRunning:       "Your focus timer is running right now.",
		RecentSessionsNone: "You haven't had any study sessions in the last seven days.",
		NextSessionNone:    "You don't have any study session scheduled in StudyAtrium right now.",
		GoalsNone:          "You don't have any study goals set up in StudyAtrium yet.",
		ProgramsNone:       "You don't have any study program set up in StudyAtrium yet.",
		ProgramProgressAsk: "Which study program would you like to know your progress in?",
		SearchNotesAsk:     "What exactly should I search your notes for?",
		NotesNone:          "You don't have any notes in StudyAtrium right now.",
		CreateNoteAsk:      "What should I note down for you?",
		NoteSaved:          "Note saved.",
		Help: "You can ask me things like: how many courses do I have, " +
			"is my focus timer running, how long have I studied today, " +
			"what are my study goals, or create a note.",
		Fallback:     "I didn't get that. Try saying: how many courses do I have.",
		NavigateHome: "You're already at Study Atrium. Just ask me something, like how many courses you have.",
		Goodbye:      "See you soon.",

		durationAnd:     "%s and %s",
		coursesCount:    "You currently have %s in StudyAtrium.",
		studyTimeNone:   "You haven't studied %s yet.",
		studyTime:       "You've studied %[2]s %[1]s.",
		recentPrefix:    "In the last seven days you've had %s",
		recentNames:     ", most recently in: %s.",
		nextSession:     "Your next study session is on %s at %s",
		nextSessionName: " for %s.",
		goalsCount:      "You have %[1]s in StudyAtrium, %[2]d of which %[3]s still open.",
		verbOne:         "is",
		verbMany:        "are",
		programsList:    "You have %s in StudyAtrium: %s.",
		programNotFound: "I couldn't find a study program named %s.",
		progressZero:    "There are currently no ECTS quotas set up for %s.",
		progress:        "You've completed %d of %d ECTS in %s.",
		searchNone:      "I couldn't find any notes about %s.",
		searchFound:     "I found %s about %s, including: %s.",
		notesOverview:   "You have %s in total in StudyAtrium.",
		noteTitle:       "Alexa note from %s",

		periodLabels: map[string]string{
			PeriodToday:     "today",
			PeriodThisWeek:  "this week",
			PeriodLastWeek:  "last week",
			PeriodThisMonth: "this month",
			PeriodLastMonth: "last month",
		},
		periodKeywords: []keyword{
			{"last month", PeriodLastMonth},
			{"previous month", PeriodLastMonth},
			{"this month", PeriodThisMonth},
			{"current month", PeriodThisMonth},
			{"last week", PeriodLastWeek},
			{"previous week", PeriodLastWeek},
			{"this week", PeriodThisWeek},
			{"current week", PeriodThisWeek},
			{"today", PeriodToday},
		},
	}
	t.word.course = [2]string{"course", "courses"}
	t.word.hour = [2]string{"hour", "hours"}
	t.word.minute = [2]string{"minute", "minutes"}
	t.word.session = [2]string{"study session", "study sessions"}
	t.word.goal = [2]string{"study goal", "study goals"}
	t.word.program = [2]string{"study program", "study programs"}
	t.word.note = [2]string{"note", "notes"}
	return t
}()
