// Package studyatrium is the StudyAtrium skill: it answers the voice intents of the skill
// package (skill-package/) by calling the user's own StudyAtrium server through the
// ports.ServerClient the core hands in. It sees no token, no API key and no server address,
// performs no I/O of its own, never reads the clock (it uses ports.SkillRequest.Now) and logs
// nothing.
package studyatrium

import (
	"context"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

// Skill is the StudyAtrium implementation of ports.Skill. It holds no state and is safe for
// concurrent use.
type Skill struct{}

var _ ports.Skill = (*Skill)(nil)

// New returns the StudyAtrium skill.
func New() *Skill { return &Skill{} }

// handler answers one intent.
type handler func(*env) ports.SkillResponse

// handlers maps every intent the skill answers to its handler. An intent not listed here is
// answered like AMAZON.FallbackIntent.
var handlers = map[string]handler{
	"TestIntent":                (*env).test,
	"CoursesIntent":             (*env).courses,
	"TimerStatusIntent":         (*env).timerStatus,
	"StudyTimeIntent":           (*env).studyTime,
	"RecentSessionsIntent":      (*env).recentSessions,
	"NextSessionIntent":         (*env).nextSession,
	"CourseGoalsIntent":         (*env).courseGoals,
	"StudyProgramsIntent":       (*env).studyPrograms,
	"ProgramProgressIntent":     (*env).programProgress,
	"SearchNotesIntent":         (*env).searchNotes,
	"NotesOverviewIntent":       (*env).notesOverview,
	"CreateNoteIntent":          (*env).createNote,
	"AMAZON.HelpIntent":         (*env).help,
	"AMAZON.FallbackIntent":     (*env).fallback,
	"AMAZON.CancelIntent":       (*env).stop,
	"AMAZON.StopIntent":         (*env).stop,
	"AMAZON.NavigateHomeIntent": (*env).navigateHome,
}

// Handle answers one request. It never returns an error: every server outcome is a
// SkillResponse with an Outcome.
func (s *Skill) Handle(ctx context.Context, req ports.SkillRequest, server ports.ServerClient) (ports.SkillResponse, error) {
	loc := req.Location
	if loc == nil {
		loc = time.UTC
	}
	e := &env{
		ctx:    ctx,
		req:    req,
		server: server,
		t:      texts.For(req.Locale),
		loc:    loc,
		now:    req.Now.In(loc),
	}
	if req.Kind == ports.KindLaunch {
		return e.ask(e.t.Welcome), nil
	}
	h, ok := handlers[req.Intent]
	if !ok {
		h = (*env).fallback
	}
	return h(e), nil
}

// Notice returns the text of a notice in a locale.
func (s *Skill) Notice(locale string, n ports.Notice) string {
	t := texts.For(locale)
	if n == ports.NoticeLinkRequired {
		return t.NotLinked
	}
	return t.Unavailable
}
