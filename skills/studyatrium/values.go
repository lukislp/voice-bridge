package studyatrium

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// The helpers below read server JSON tolerantly: a missing or mistyped field is an absent
// value, never a failure (the server's payloads are not under the skill's control).

// truthy reports whether a JSON value counts as set: not null, not false, not zero, not an
// empty string, array or object.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case object:
		return len(x) > 0
	}
	return true
}

// text renders a JSON scalar as text; null and non-scalars render as "".
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// textOr is text of o[key], or def when the field is absent or null.
func textOr(o object, key, def string) string {
	if v, ok := o[key]; ok && v != nil {
		return text(v)
	}
	return def
}

// truncate converts a JSON number to an int, dropping the fraction; ok is false for
// non-numbers and values outside the int range.
func truncate(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int(f), true
}

// idKey returns a comparable key for a JSON id or group value.
func idKey(v any) (string, bool) {
	switch x := v.(type) {
	case float64:
		return "n:" + strconv.FormatFloat(x, 'g', -1, 64), true
	case string:
		return "s:" + x, true
	}
	return "", false
}

// timestampLayouts are the shapes of a session timestamp without a zone: the server sends
// local time. Go also reads a fractional second after the seconds field.
var timestampLayouts = []string{
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
}

// parseLocal reads a session timestamp as an instant. The server sends naive local
// timestamps, read in loc; a timestamp with an offset ("...Z", "...+02:00") is valid ISO 8601
// too and is taken at face value. The second form once crashed every comparison of the old
// implementation (found by its fuzzer), so both shapes are handled here. ok is false when the
// value is not a timestamp.
func parseLocal(v any, loc *time.Location) (time.Time, bool) {
	s, isString := v.(string)
	if !isString {
		return time.Time{}, false
	}
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(loc), true
	}
	for _, layout := range timestampLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
