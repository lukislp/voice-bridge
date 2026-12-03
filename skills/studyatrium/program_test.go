package studyatrium

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

func TestProgramProgress(t *testing.T) {
	customPrograms := `[{"id":42,"name":"Informatik B.Sc."},{"id":7,"name":"Mathematik"}]`
	tests := []struct {
		name, locale, query string
		replies             map[string]reply
		want                string
		wantPaths           []string // in any order after the first
	}{
		{
			name: "custom program computes ECTS progress", locale: "de-DE", query: "Informatik",
			replies: map[string]reply{
				"/api/studyprograms":    ok(customPrograms),
				"/api/studyprograms/42": ok(`{"id":42,"name":"Informatik B.Sc.","groupEctsQuotas":{"Pflicht":60,"Wahlpflicht":30}}`),
				"/api/courses": ok(`[{"id":1,"ects":10,"group":"Pflicht"},{"id":2,"ects":5,"group":"Pflicht"},
					{"id":3,"ects":8,"group":"Wahlpflicht"},{"id":4,"ects":6,"group":"Sonstiges"}]`),
				"/api/coursegoals": ok(`[{"courseId":1,"completedAt":"2026-08-01T10:00:00"},{"courseId":2,"completedAt":null},
					{"courseId":3,"completedAt":"2026-08-02T10:00:00"},{"courseId":4,"completedAt":"2026-08-03T10:00:00"}]`),
			},
			want:      "Du hast 18 von 90 ECTS in Informatik B.Sc. abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/studyprograms/42", "/api/courses", "/api/coursegoals"},
		},
		{
			name: "fuzzy match of a dropped letter", locale: "de-DE", query: "applied artifical intelligence",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":7,"name":"Applied Artificial Intelligence"}]`),
				"/api/studyprograms/7": ok(`{"id":7,"name":"Applied Artificial Intelligence","groupEctsQuotas":{"Pflicht":60}}`),
				"/api/courses":         ok(`[{"id":1,"ects":10,"group":"Pflicht"}]`),
				"/api/coursegoals":     ok(`[{"courseId":1,"completedAt":"2026-01-01T00:00:00"}]`),
			},
			want: "Du hast 10 von 60 ECTS in Applied Artificial Intelligence abgeschlossen.",
		},
		{
			name: "built-in program reads the metrics summary", locale: "de-DE", query: "applied artificial intelligence",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":null,"name":"Applied Artificial Intelligence","isBuiltIn":true}]`),
				"/api/metrics/summary": ok(`{"ects":{"earned":15,"total":50}}`),
				"/api/studyprograms/0": {status: 500},
				"/api/courses":         {status: 500},
				"/api/coursegoals":     {status: 500},
			},
			want:      "Du hast 15 von 50 ECTS in Applied Artificial Intelligence abgeschlossen.",
			wantPaths: []string{"/api/studyprograms", "/api/metrics/summary"},
		},
		{
			name: "built-in program without ECTS data", locale: "en-US", query: "informatics",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"name":"Informatics"}]`),
				"/api/metrics/summary": ok(`{"ects":null}`),
			},
			want: "There are currently no ECTS quotas set up for Informatics.",
		},
		{
			name: "no matching program stops early", locale: "de-DE", query: "Philosophie",
			replies:   map[string]reply{"/api/studyprograms": ok(`[{"id":1,"name":"Informatik"}]`)},
			want:      "Ich konnte keinen Studiengang namens Philosophie finden.",
			wantPaths: []string{"/api/studyprograms"},
		},
		{
			name: "en no match", locale: "en-GB", query: "Chemistry",
			replies: map[string]reply{"/api/studyprograms": ok(`[{"id":1,"name":"Physics"}]`)},
			want:    "I couldn't find a study program named Chemistry.",
		},
		{
			name: "en progress", locale: "en-US", query: "Computer Science",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":3,"name":"Computer Science"}]`),
				"/api/studyprograms/3": ok(`{"name":"Computer Science","groupEctsQuotas":{"core":50}}`),
				"/api/courses":         ok(`[{"id":9,"ects":15,"group":"core"}]`),
				"/api/coursegoals":     ok(`[{"courseId":9,"completedAt":"x"}]`),
			},
			want: "You've completed 15 of 50 ECTS in Computer Science.",
		},
		{
			name: "program without quotas", locale: "de-DE", query: "Mathematik",
			replies: map[string]reply{
				"/api/studyprograms":   ok(`[{"id":"7","name":"Mathematik"}]`),
				"/api/studyprograms/7": ok(`{"id":7,"name":"Mathematik"}`),
				"/api/courses":         ok(`[]`),
				"/api/coursegoals":     ok(`[]`),
			},
			want: "Für Mathematik sind aktuell keine ECTS-Quoten hinterlegt.",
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
			paths := server.paths()
			if paths[0] != "/api/studyprograms" {
				t.Errorf("first call = %s, want the program list", paths[0])
			}
			if len(paths) != len(tc.wantPaths) {
				t.Fatalf("calls = %v, want %v", paths, tc.wantPaths)
			}
			seen := map[string]bool{}
			for _, p := range paths {
				seen[p] = true
			}
			for _, p := range tc.wantPaths {
				if !seen[p] {
					t.Errorf("missing call to %s (calls = %v)", p, paths)
				}
			}
			for _, c := range server.calls {
				if c.path == "/api/metrics/summary" && c.query.Get("program") != "0" {
					t.Errorf("metrics query = %v, want program=0", c.query)
				}
			}
		})
	}
}

func TestProgramProgressUnparsableID(t *testing.T) {
	server := newServer(map[string]reply{"/api/studyprograms": ok(`[{"id":"abc","name":"X"}]`)})
	got := run(t, intent("ProgramProgressIntent", "en-US", map[string]string{"ProgramName": "x"}), server)
	if got.Outcome != ports.OutcomeUnavailable {
		t.Errorf("outcome = %q", got.Outcome)
	}
}

func TestProgramProgressCallsRunInParallel(t *testing.T) {
	var running, peak atomic.Int32
	arrived := make(chan struct{}, 3)
	release := make(chan struct{})
	server := newServer(map[string]reply{
		"/api/studyprograms":   ok(`[{"id":5,"name":"Physik"}]`),
		"/api/studyprograms/5": ok(`{"name":"Physik","groupEctsQuotas":{"a":10}}`),
		"/api/courses":         ok(`[]`),
		"/api/coursegoals":     ok(`[]`),
	})
	server.onCall = func(ctx context.Context, path string) error {
		if path == "/api/studyprograms" {
			return nil
		}
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		arrived <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		running.Add(-1)
		return nil
	}
	done := make(chan ports.SkillResponse, 1)
	go func() {
		got, _ := New().Handle(context.Background(), intent("ProgramProgressIntent", "de-DE",
			map[string]string{"ProgramName": "Physik"}), server)
		done <- got
	}()
	// All three follow-up calls must be in flight before any of them is answered.
	for i := 0; i < 3; i++ {
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of 3 follow-up calls started: they do not run in parallel", i)
		}
	}
	close(release)
	got := <-done
	if peak.Load() != 3 {
		t.Errorf("peak concurrency = %d, want 3", peak.Load())
	}
	if !strings.HasPrefix(got.Speech, "Du hast 0 von 10 ECTS in Physik abgeschlossen.") {
		t.Errorf("speech = %q", got.Speech)
	}
}

func TestProgramProgressFirstFailureCancelsTheOthers(t *testing.T) {
	server := newServer(map[string]reply{
		"/api/studyprograms":   ok(`[{"id":5,"name":"Physik"}]`),
		"/api/studyprograms/5": {status: 403},
		"/api/courses":         ok(`[]`),
		"/api/coursegoals":     ok(`[]`),
	})
	server.onCall = func(ctx context.Context, path string) error {
		if path == "/api/courses" || path == "/api/coursegoals" {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
				return errors.New("not cancelled")
			}
		}
		return nil
	}
	start := time.Now()
	got := run(t, intent("ProgramProgressIntent", "en-US", map[string]string{"ProgramName": "Physik"}), server)
	if got.Outcome != ports.OutcomePermissionMissing {
		t.Errorf("outcome = %q, want the first failure (403)", got.Outcome)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the slow calls were not cancelled")
	}
}

func TestFindProgramByName(t *testing.T) {
	programs := []object{
		{"name": "Informatik B.Sc."},
		{"name": "Mathematik"},
		{"name": "Applied Artificial Intelligence"},
		{"id": float64(1)}, // a program without a name
	}
	tests := []struct {
		query string
		want  int // index, -1 for none
	}{
		{"Informatik", 0},
		{"  mathematik  ", 1},
		{"KI Informatik B.Sc. Vertiefung", 0}, // the program name is contained in the query
		{"applied artifical intelligence", 2},
		{"", -1},
		{"   ", -1},
	}
	for _, tc := range tests {
		got := findProgramByName(programs[:3], tc.query)
		switch {
		case tc.want < 0 && got != nil:
			t.Errorf("%q matched %v", tc.query, got)
		case tc.want >= 0 && (got == nil || textOr(got, "name", "") != textOr(programs[tc.want], "name", "")):
			t.Errorf("%q = %v, want %v", tc.query, got, programs[tc.want])
		}
	}
	if got := findProgramByName(programs[:3], "Philosophie"); got != nil {
		t.Errorf("Philosophie matched %v", got)
	}
	// Python quirk kept: an empty name is contained in every query.
	if got := findProgramByName(programs[3:], "anything"); got == nil {
		t.Error("a program without a name does not match")
	}
}

func TestProgramProgressHelperIsTolerant(t *testing.T) {
	// Odd shapes must never panic and count nothing.
	detail := object{"groupEctsQuotas": object{"a": float64(10), "b": "x", "c": nil}}
	courses := []object{
		{"id": []any{1}, "ects": float64(5), "group": "a"},
		{"id": float64(1), "ects": "5", "group": "a"},
		{"id": float64(1), "ects": float64(5), "group": float64(3)},
		{"id": float64(2), "ects": float64(5), "group": "a"},
		{"id": "k", "ects": float64(2.9), "group": "a"},
	}
	goals := []object{
		{"courseId": object{"x": 1}, "completedAt": "x"},
		{"courseId": nil, "completedAt": "x"},
		{"courseId": float64(1), "completedAt": "x"},
		{"courseId": "k", "completedAt": true},
	}
	completed, total := programProgress(detail, courses, goals)
	if completed != 2 || total != 10 {
		t.Errorf("progress = %d of %d, want 2 of 10", completed, total)
	}
	if c, tot := programProgress(object{"groupEctsQuotas": "x"}, nil, nil); c != 0 || tot != 0 {
		t.Errorf("non-object quotas = %d of %d", c, tot)
	}
}

func TestParallelRecoversAPanic(t *testing.T) {
	e := &env{ctx: context.Background()}
	err := e.parallel(
		func(*env) error { panic("boom") },
		func(*env) error { return nil },
	)
	if !errors.Is(err, errPanicked) {
		t.Fatalf("err = %v, want errPanicked", err)
	}
	if err := e.parallel(func(*env) error { return nil }); err != nil {
		t.Fatalf("err = %v", err)
	}
}
