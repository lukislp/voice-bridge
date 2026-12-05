package studyatrium

import (
	"errors"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// everyServerIntent lists each intent that calls the server, with the slots it needs and the
// path whose failure it must map.
var everyServerIntent = []struct {
	intent string
	slots  map[string]string
	path   string
}{
	{"CoursesIntent", nil, "/api/metrics/summary"},
	{"TimerStatusIntent", nil, "/api/timerstate"},
	{"StudyTimeIntent", nil, "/api/metrics/summary"},
	{"RecentSessionsIntent", nil, "/api/sessions/history"},
	{"NextSessionIntent", nil, "/api/sessions"},
	{"CourseGoalsIntent", nil, "/api/coursegoals"},
	{"StudyProgramsIntent", nil, "/api/studyprograms"},
	{"ProgramProgressIntent", map[string]string{"ProgramName": "x"}, "/api/studyprograms"},
	{"SearchNotesIntent", map[string]string{"SearchQuery": "x"}, "/api/notes/search"},
	{"NotesOverviewIntent", nil, "/api/notes"},
	{"CreateNoteIntent", map[string]string{"NoteContent": "x"}, "/api/notes"},
}

func TestServerFailuresMapToOutcomes(t *testing.T) {
	failures := []struct {
		name    string
		reply   reply
		outcome ports.Outcome
		end     bool
		de, en  string // text in the speech
	}{
		{"transport error", reply{err: errors.New("dial")}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"server error 500", reply{status: 500, body: "boom"}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"server error 503", reply{status: 503}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"not found 404", reply{status: 404}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"unexpected 3xx", reply{status: 302}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"unauthorized 401", reply{status: 401}, ports.OutcomeLinkRequired, true,
			"Deine Verknüpfung ist abgelaufen.", "Your account link has expired."},
		{"forbidden 403", reply{status: 403}, ports.OutcomePermissionMissing, false,
			"Dem Skill fehlt eine Berechtigung auf deinem Server.", "The skill is missing a permission on your server."},
		{"malformed JSON", reply{status: 200, body: `{"broken`}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		{"JSON of the wrong shape", reply{status: 200, body: `"text"`}, ports.OutcomeUnavailable, false,
			"StudyAtrium konnte gerade nicht erreicht werden.", "StudyAtrium couldn't be reached right now."},
		// The server answered, so "not reachable" would send the user looking for a network fault.
		{"answer over the size limit", tooLarge, ports.OutcomeUnavailable, false,
			"Dein StudyAtrium-Server hat geantwortet, aber mit mehr Daten, als ich vorlesen kann.",
			"Your StudyAtrium server answered, but with more data than I can read out."},
	}
	for _, in := range everyServerIntent {
		for _, f := range failures {
			if in.intent == "CreateNoteIntent" && strings.Contains(f.name, "JSON") {
				continue // the answer's body of a write is never read
			}
			for _, locale := range []string{"de-DE", "en-GB"} {
				t.Run(in.intent+"/"+f.name+"/"+locale, func(t *testing.T) {
					server := newServer(map[string]reply{in.path: f.reply})
					got := run(t, intent(in.intent, locale, in.slots), server)
					want, follow := f.en, followEN
					if locale == "de-DE" {
						want, follow = f.de, followDE
					}
					if !strings.Contains(got.Speech, want) {
						t.Errorf("speech = %q, want it to contain %q", got.Speech, want)
					}
					if got.Outcome != f.outcome || got.EndSession != f.end {
						t.Errorf("outcome %q end %v, want %q end %v", got.Outcome, got.EndSession, f.outcome, f.end)
					}
					if f.end {
						if got.Reprompt != "" {
							t.Errorf("a closed session has reprompt %q", got.Reprompt)
						}
					} else if got.Reprompt != follow || !strings.HasSuffix(got.Speech, follow) {
						t.Errorf("session not kept open with the follow-up: %+v", got)
					}
				})
			}
		}
	}
}

func TestEveryServerIntentIsCovered(t *testing.T) {
	covered := map[string]bool{}
	for _, in := range everyServerIntent {
		covered[in.intent] = true
	}
	static := map[string]bool{
		"TestIntent": true, "AMAZON.HelpIntent": true, "AMAZON.FallbackIntent": true, "AMAZON.CancelIntent": true,
		"AMAZON.StopIntent": true, "AMAZON.NavigateHomeIntent": true, "AMAZON.YesIntent": true, "AMAZON.NoIntent": true,
	}
	for name := range handlers {
		if !covered[name] && !static[name] {
			t.Errorf("intent %s has no failure-mapping test", name)
		}
	}
}
