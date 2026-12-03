package studyatrium

import (
	"math"
	"testing"
	"time"
)

func TestRatio(t *testing.T) {
	// Expected values are those of Python's difflib.SequenceMatcher(None, a, b).ratio().
	tests := []struct {
		a, b string
		want float64
	}{
		{"", "", 1},
		{"abc", "", 0},
		{"abcd", "abcd", 1},
		{"abcd", "bcde", 0.75},
		{"apple", "appel", 0.8},
		{"ape", "appel", 0.75},
		{"peach", "appel", 0.4},
		{"applied artificial intelligence", "applied artifical intelligence", 60.0 / 61},
		{"ä", "ä", 1}, // runes, not bytes
		{"äb", "ab", 0.5},
		{"a b c", "x y z", 2.0 * 2 / 10},
	}
	for _, tc := range tests {
		if got := ratio(tc.a, tc.b); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("ratio(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCloseMatch(t *testing.T) {
	tests := []struct {
		name   string
		word   string
		names  []string
		cutoff float64
		want   int
	}{
		{"difflib docs example", "appel", []string{"ape", "apple", "peach", "puppy"}, 0.6, 1},
		{"below the cutoff", "appel", []string{"ape", "apple"}, 0.9, -1},
		{"no names", "x", nil, 0.5, -1},
		{"equal ratios go to the name that sorts last", "ab", []string{"aa", "ac"}, 0.4, 1},
		{"identical names keep the first index", "ab", []string{"zz", "ab", "ab"}, 0.4, 1},
	}
	for _, tc := range tests {
		got, ok := closeMatch(tc.word, tc.names, tc.cutoff)
		if tc.want < 0 {
			if ok {
				t.Errorf("%s: matched index %d", tc.name, got)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("%s: got %d, %v, want %d", tc.name, got, ok, tc.want)
		}
	}
}

func TestParseLocal(t *testing.T) {
	ny := zone("America/New_York")
	tests := []struct {
		name  string
		in    any
		loc   *time.Location
		want  time.Time
		valid bool
	}{
		{"naive is read in the server zone", "2026-08-30T12:00:00", berlin, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"same text, another zone", "2026-08-30T12:00:00", ny, time.Date(2026, 8, 30, 16, 0, 0, 0, time.UTC), true},
		{"fraction of a second", "2026-08-30T12:00:00.123456", berlin, time.Date(2026, 8, 30, 10, 0, 0, 123456000, time.UTC), true},
		{"space separator", "2026-08-30 12:00:00", berlin, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"without seconds", "2026-08-30T12:00", berlin, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"space without seconds", "2026-08-30 12:00", berlin, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"date only", "2026-08-30", berlin, time.Date(2026, 8, 29, 22, 0, 0, 0, time.UTC), true},
		{"Z is an instant", "2026-08-30T12:00:00Z", berlin, time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC), true},
		{"offset is an instant", "2026-08-30T12:00:00+02:00", ny, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"padded", " 2026-08-30T12:00:00 ", berlin, time.Date(2026, 8, 30, 10, 0, 0, 0, time.UTC), true},
		{"edge of the range does not overflow", "0001-01-01T00:00:00Z", ny, time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), true},
		{"garbage", "yesterday", berlin, time.Time{}, false},
		{"empty", "", berlin, time.Time{}, false},
		{"number", float64(5), berlin, time.Time{}, false},
		{"null", nil, berlin, time.Time{}, false},
	}
	for _, tc := range tests {
		got, ok := parseLocal(tc.in, tc.loc)
		if ok != tc.valid || (ok && !got.Equal(tc.want)) {
			t.Errorf("%s: parseLocal(%v) = %v, %v, want %v, %v", tc.name, tc.in, got, ok, tc.want, tc.valid)
		}
	}
}

func TestTolerantReaders(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{nil, false}, {false, false}, {true, true}, {float64(0), false}, {float64(2), true},
		{"", false}, {"x", true}, {[]any{}, false}, {[]any{1}, true}, {object{}, false}, {object{"a": 1}, true},
		{struct{}{}, true},
	} {
		if got := truthy(tc.v); got != tc.want {
			t.Errorf("truthy(%v) = %v", tc.v, got)
		}
	}
	for _, tc := range []struct {
		v    any
		want string
	}{{"a", "a"}, {float64(3), "3"}, {float64(2.5), "2.5"}, {true, "true"}, {nil, ""}, {object{}, ""}} {
		if got := text(tc.v); got != tc.want {
			t.Errorf("text(%v) = %q", tc.v, got)
		}
	}
	o := object{"a": "x", "b": nil}
	if textOr(o, "a", "-") != "x" || textOr(o, "b", "-") != "-" || textOr(o, "c", "-") != "-" {
		t.Error("textOr")
	}
	if n, ok := truncate(float64(-2.9)); n != -2 || !ok {
		t.Errorf("truncate(-2.9) = %d, %v", n, ok)
	}
	for _, v := range []any{"1", nil, math.NaN(), math.Inf(1), 1e300} {
		if _, ok := truncate(v); ok {
			t.Errorf("truncate(%v) is ok", v)
		}
	}
	if k1, ok1 := idKey(float64(1)); !ok1 {
		t.Error("idKey(1)")
	} else if k2, _ := idKey("1"); k1 == k2 {
		t.Error("the number 1 and the string \"1\" share a key")
	}
	if _, ok := idKey(nil); ok {
		t.Error("idKey(nil)")
	}
	if n, ok := programID(" 12 "); n != 12 || !ok {
		t.Errorf("programID = %d, %v", n, ok)
	}
}
