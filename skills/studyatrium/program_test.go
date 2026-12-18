package studyatrium

import (
	"slices"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestProgramProgress(t *testing.T) {
	const programs = `[{"id":null,"name":"Applied Artificial Intelligence","isBuiltIn":true},` +
		`{"id":42,"name":"Informatik B.Sc."},{"id":"7","name":"Mathematik"}]`
	tests := []struct {
		name, locale, query string
		replies             map[string]reply
		want                string
		wantPaths           []string
		wantProgram         string // the summary's program parameter, "" for none (the active program)
	}{
		{
			name: "custom program reads its summary", locale: "de-DE", query: "Informatik",
			replies: map[string]reply{
				"/api/studyprograms":   ok(programs),
				"/api/metrics/summary": ok(`{"program":{"id":42,"name":"Informatik B.Sc."},"ects":{"earned":18,"total":90}}`),
			},
			want:      "Du hast 18 von 90 ECTS in Informatik B.Sc. abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"}, wantProgram: "42",
		},
		{
			name: "a string id is read as a number", locale: "de-DE", query: "Mathe Matik",
			replies: map[string]reply{
				"/api/studyprograms":   ok(programs),
				"/api/metrics/summary": ok(`{"program":{"id":7,"name":"Mathematik"},"ects":{"earned":5,"total":180}}`),
			},
			want:      "Du hast 5 von 180 ECTS in Mathematik abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"}, wantProgram: "7",
		},
		{
			name: "a program without an id (older server) asks for the active program", locale: "de-DE", query: "applied artifical intelligence",
			replies: map[string]reply{
				"/api/studyprograms":   ok(programs),
				"/api/metrics/summary": ok(`{"program":{"id":null,"name":"Applied Artificial Intelligence"},"ects":{"earned":15,"total":180}}`),
			},
			want:      "Du hast 15 von 180 ECTS in Applied Artificial Intelligence abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"}, wantProgram: "",
		},
		{
			name: "the former built-in program has a numeric id since 5.0.0", locale: "de-DE", query: "applied",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":100001,"name":"Applied Artificial Intelligence","isBuiltIn":false},{"id":42,"name":"Informatik B.Sc."}]`),
				"/api/metrics/summary": ok(`{"program":{"id":100001,"name":"Applied Artificial Intelligence"},"ects":{"earned":15,"total":180}}`),
			},
			want:      "Du hast 15 von 180 ECTS in Applied Artificial Intelligence abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"}, wantProgram: "100001",
		},
		{
			name: "no name answers for the active program", locale: "de-DE", query: "",
			replies: map[string]reply{
				"/api/metrics/summary": ok(`{"program":{"id":42,"name":"Informatik B.Sc."},"ects":{"earned":30,"total":180}}`),
			},
			want:      "Du hast 30 von 180 ECTS in Informatik B.Sc. abgeschlossen.",
			wantPaths: []string{"/api/metrics/summary"},
		},
		{
			name: "en no name", locale: "en-US", query: "   ",
			replies: map[string]reply{
				"/api/metrics/summary": ok(`{"program":{"name":"Computer Science"},"ects":{"earned":15,"total":50}}`),
			},
			want:      "You've completed 15 of 50 ECTS in Computer Science.",
			wantPaths: []string{"/api/metrics/summary"},
		},
		{
			name: "the only program is taken whatever was said", locale: "de-DE", query: "Philosophie",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":3,"name":"Physik"}]`),
				"/api/metrics/summary": ok(`{"program":{"name":"Physik"},"ects":{"earned":0,"total":10}}`),
			},
			want:      "Du hast 0 von 10 ECTS in Physik abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"}, wantProgram: "3",
		},
		{
			name: "without a program name in the summary the list's name is spoken", locale: "en-GB", query: "Informatik",
			replies: map[string]reply{
				"/api/studyprograms":   ok(programs),
				"/api/metrics/summary": ok(`{"ects":{"earned":1,"total":2}}`),
			},
			want: "You've completed 1 of 2 ECTS in Informatik B.Sc..",
		},
		{
			name: "program without ECTS", locale: "en-US", query: "mathematik",
			replies: map[string]reply{
				"/api/studyprograms":   ok(programs),
				"/api/metrics/summary": ok(`{"program":{"name":"Mathematik"},"ects":null}`),
			},
			want: "There are currently no ECTS quotas set up for Mathematik.",
		},
		{
			name: "no matching program stops early", locale: "de-DE", query: "Philosophie",
			replies:   map[string]reply{"/api/studyprograms": ok(programs)},
			want:      "Ich konnte keinen Studiengang namens Philosophie finden.",
			wantPaths: []string{"/api/studyprograms"},
		},
		{
			name: "en no match", locale: "en-GB", query: "Chemistry",
			replies: map[string]reply{"/api/studyprograms": ok(programs)},
			want:    "I couldn't find a study program named Chemistry.",
		},
		{
			name: "no programs at all", locale: "en-US", query: "Chemistry",
			replies:   map[string]reply{"/api/studyprograms": ok(`[]`)},
			want:      "You don't have any study program set up in StudyAtrium yet.",
			wantPaths: []string{"/api/studyprograms"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer(tc.replies)
			got := run(t, intent("ProgramProgressIntent", tc.locale, map[string]string{"ProgramName": tc.query}), server)
			if !strings.HasPrefix(got.Speech, tc.want+" ") {
				t.Errorf("speech = %q, want prefix %q", got.Speech, tc.want)
			}
			if tc.wantPaths == nil {
				return
			}
			if paths := server.paths(); !slices.Equal(paths, tc.wantPaths) {
				t.Fatalf("calls = %v, want %v", paths, tc.wantPaths)
			}
			for _, c := range server.calls {
				if c.path != "/api/metrics/summary" {
					continue
				}
				if c.query.Get("program") != tc.wantProgram || len(c.query) > 1 || (tc.wantProgram == "" && len(c.query) != 0) {
					t.Errorf("summary query = %v, want program=%q", c.query, tc.wantProgram)
				}
			}
		})
	}
}

func TestProgramProgressUnusableAnswers(t *testing.T) {
	for _, tc := range []struct{ name, programs, summary string }{
		{"unparsable id", `[{"id":"abc","name":"X"},{"id":2,"name":"Y"}]`, `{}`},
		{"negative id", `[{"id":-1,"name":"X"},{"id":2,"name":"Y"}]`, `{}`},
		{"summary without any program name", ``, `{"ects":{"earned":1,"total":2}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "x"
			if tc.programs == "" {
				query = ""
			}
			server := newServer(map[string]reply{"/api/studyprograms": ok(tc.programs), "/api/metrics/summary": ok(tc.summary)})
			got := run(t, intent("ProgramProgressIntent", "en-US", map[string]string{"ProgramName": query}), server)
			if got.Outcome != ports.OutcomeUnavailable {
				t.Errorf("outcome = %q, speech %q", got.Outcome, got.Speech)
			}
		})
	}
}

func TestProgramProgressActiveProgramFailure(t *testing.T) {
	server := newServer(map[string]reply{"/api/metrics/summary": {status: 401}})
	got := run(t, intent("ProgramProgressIntent", "de-DE", nil), server)
	if got.Outcome != ports.OutcomeLinkRequired {
		t.Errorf("outcome = %q", got.Outcome)
	}
}

func TestFindProgramByName(t *testing.T) {
	programs := []object{
		{"name": "Informatik B.Sc."},
		{"name": "Wirtschaftsinformatik"},
		{"name": "Applied Artificial Intelligence"},
		{"name": "Künstliche Intelligenz (M.Sc.)"},
		{"name": "Data Science Master of Science"},
		{"name": "Mathematik"},
		{"id": float64(1)}, // a program without a name
	}
	tests := []struct {
		query string
		want  int // index, -1 for none
	}{
		{"Informatik", 0},                     // the same words before a longer name containing them
		{"informatik bachelor", 0},            // the degree said differently
		{"Informatik Bachelor of Science", 0}, // ... or in full
		{"informatik b sc", 0},                // ... or letter by letter
		{"  mathematik  ", 5},                 // spaces and case
		{"KI Informatik B.Sc. Vertiefung", 0}, // the program name is contained in the query
		{"wirtschafts informatik", 1},         // a compound said as two words
		{"applied artifical intelligence", 2}, // one dropped letter
		{"artificial intelligenz applied", 2}, // the English name said in German, words reordered
		{"KI", 3},                             // initials
		{"künstliche intelligenz master", 3},  // the degree in the name and in the query
		{"data science", 4},                   // "Master of Science" is the degree, not the subject
		{"", -1},
		{"   ", -1},
		{"Philosophie", -1},
		{"Chemie", -1},
	}
	for _, tc := range tests {
		got := findProgramByName(programs, tc.query)
		switch {
		case tc.want < 0 && got != nil:
			t.Errorf("%q matched %v", tc.query, got)
		case tc.want >= 0 && (got == nil || textOr(got, "name", "") != textOr(programs[tc.want], "name", "")):
			t.Errorf("%q = %v, want %v", tc.query, got, programs[tc.want])
		}
	}
	// A program without a name matches nothing: it used to be contained in every query and win
	// over a real match listed after it.
	if got := findProgramByName([]object{{"id": float64(1)}, {"name": "Physik"}}, "Physik"); textOr(got, "name", "") != "Physik" {
		t.Errorf("Physik = %v", got)
	}
}

func TestFindProgramByNameShortQueries(t *testing.T) {
	// The audit's probes: initials win over a containment, and a one or two letter query
	// matches no name it merely occurs in.
	tests := []struct {
		programs []string
		query    string
		want     string // "" for none
	}{
		{[]string{"Musikinformatik", "Künstliche Intelligenz"}, "KI", "Künstliche Intelligenz"},
		{[]string{"Mathematik", "Informatik B.Sc."}, "a", ""},
		{[]string{"Mathematik", "Informatik B.Sc."}, "in", ""},
		{[]string{"Mathematik", "Informatik B.Sc."}, "mat", "Mathematik"},
		{[]string{"Mathematik", "Informatik B.Sc."}, "Info", "Informatik B.Sc."},
	}
	for _, tc := range tests {
		programs := make([]object, len(tc.programs))
		for i, name := range tc.programs {
			programs[i] = object{"name": name}
		}
		got := findProgramByName(programs, tc.query)
		if name := textOr(got, "name", ""); name != tc.want {
			t.Errorf("%v / %q = %q, want %q", tc.programs, tc.query, name, tc.want)
		}
	}
}

func TestNameWords(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"Informatik B.Sc.", []string{"informatik"}},
		{"Informatik (B. Sc.)", []string{"informatik"}},
		{"Master of Arts Philosophie", []string{"philosophie"}},
		{"Bachelor of", []string{"bachelor", "of"}}, // nothing else remains: keep the words
		{"Bachelor", []string{"bachelor"}},
		{"Software-Engineering", []string{"software", "engineering"}},
		{"Lehramt Mathe/Physik", []string{"lehramt", "mathe", "physik"}},
		{"", []string{}},
	}
	for _, tc := range tests {
		if got := nameWords(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("nameWords(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProgramParam(t *testing.T) {
	tests := []struct {
		in   any
		want string
		ok   bool
	}{
		{nil, "", true}, // no parameter: program=0 resolves to no program since 5.0.0
		{float64(42), "42", true},
		{" 7 ", "7", true},
		{"abc", "", false},
		{float64(0), "", false},
		{float64(-3), "", false},
		{true, "", false},
	}
	for _, tc := range tests {
		if got, ok := programParam(tc.in); got != tc.want || ok != tc.ok {
			t.Errorf("programParam(%v) = %q, %v", tc.in, got, ok)
		}
	}
}
