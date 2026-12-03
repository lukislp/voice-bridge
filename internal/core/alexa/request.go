// Package alexa is the Alexa request and response model and its verification rules (ADR 0001,
// section 8). It is part of the core: it does no I/O, reads no clock and imports the standard
// library only. The event adapter hands it the raw JSON; the voice use case verifies and
// dispatches.
package alexa

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// Limits of a request.
const (
	// MaxRequestBytes caps a request body before it is decoded.
	MaxRequestBytes = 128 << 10
	// Version is the only envelope version.
	Version = "1.0"
	// TimestampTolerance is how far a request's timestamp may be from the clock.
	TimestampTolerance = 150 * time.Second
)

// Request types the core knows.
const (
	TypeLaunch       = "LaunchRequest"
	TypeIntent       = "IntentRequest"
	TypeSessionEnded = "SessionEndedRequest"
	TypeException    = "System.ExceptionEncountered"
)

// Verification errors. A request that fails one gets no skill response.
var (
	ErrMalformed        = errors.New("alexa: malformed request")
	ErrTooLarge         = errors.New("alexa: request too large")
	ErrVersion          = errors.New("alexa: unsupported envelope version")
	ErrWrongApplication = errors.New("alexa: request for another skill")
	ErrStale            = errors.New("alexa: request timestamp outside the tolerance")
	ErrUnknownType      = errors.New("alexa: unknown request type")
)

// Envelope is the part of an Alexa request the bridge reads. Members it does not read are
// ignored: Amazon adds members over time, and refusing them would break the skill. Every
// member it reads is typed; a wrong type is ErrMalformed.
type Envelope struct {
	Version string   `json:"version"`
	Session *Session `json:"session"`
	Context Context  `json:"context"`
	Request Body     `json:"request"`
}

// Session is the session object.
type Session struct {
	New         bool        `json:"new"`
	SessionID   string      `json:"sessionId"`
	Application Application `json:"application"`
	User        User        `json:"user"`
}

// Context holds the System object.
type Context struct {
	System System `json:"System"`
}

// System is context.System.
type System struct {
	Application Application `json:"application"`
	User        User        `json:"user"`
}

// Application names the skill.
type Application struct {
	ApplicationID string `json:"applicationId"`
}

// User carries the account-linking access token.
type User struct {
	UserID      string `json:"userId"`
	AccessToken string `json:"accessToken"`
}

// Body is the request object.
type Body struct {
	Type        string    `json:"type"`
	RequestID   string    `json:"requestId"`
	Timestamp   Timestamp `json:"timestamp"`
	Locale      string    `json:"locale"`
	DialogState string    `json:"dialogState"`
	Intent      *Intent   `json:"intent"`
	Reason      string    `json:"reason"`
}

// Intent is an intent with its slots.
type Intent struct {
	Name               string          `json:"name"`
	ConfirmationStatus string          `json:"confirmationStatus"`
	Slots              map[string]Slot `json:"slots"`
}

// Slot is one slot.
type Slot struct {
	Name        string       `json:"name"`
	Value       string       `json:"value"`
	Resolutions *Resolutions `json:"resolutions"`
}

// Resolutions holds the entity resolution of a slot.
type Resolutions struct {
	PerAuthority []Authority `json:"resolutionsPerAuthority"`
}

// Authority is one entity resolution authority.
type Authority struct {
	Status struct {
		Code string `json:"code"`
	} `json:"status"`
	Values []struct {
		Value struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"value"`
	} `json:"values"`
}

// Resolved returns the first successful entity resolution of the slot.
func (s Slot) Resolved() (id, name string) {
	if s.Resolutions == nil {
		return "", ""
	}
	for _, a := range s.Resolutions.PerAuthority {
		if a.Status.Code == "ER_SUCCESS_MATCH" && len(a.Values) > 0 {
			return a.Values[0].Value.ID, a.Values[0].Value.Name
		}
	}
	return "", ""
}

// Timestamp is a request timestamp. Alexa sends an ISO 8601 string; some request types have
// been seen with epoch milliseconds, which are accepted too.
type Timestamp struct{ time.Time }

// UnmarshalJSON reads either form.
func (t *Timestamp) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return ErrMalformed
		}
		t.Time = v.UTC()
		return nil
	}
	ms, err := strconv.ParseInt(string(bytes.TrimSpace(b)), 10, 64)
	if err != nil {
		return ErrMalformed
	}
	t.Time = time.UnixMilli(ms).UTC()
	return nil
}

// Parse decodes a request body: at most MaxRequestBytes, exactly one JSON object.
func Parse(data []byte) (Envelope, error) {
	if len(data) > MaxRequestBytes {
		return Envelope{}, ErrTooLarge
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Envelope{}, ErrMalformed
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var e Envelope
	if err := dec.Decode(&e); err != nil || dec.InputOffset() != int64(len(trimmed)) {
		return Envelope{}, ErrMalformed
	}
	return e, nil
}

// Verify applies the checks of ADR 0001, section 8.2: the envelope version, the skill id in
// context.System.application and, when present, in session.application, the timestamp
// within TimestampTolerance of now, and a known request type (an IntentRequest with an intent).
func Verify(e Envelope, skillID string, now time.Time) error {
	if e.Version != Version {
		return ErrVersion
	}
	if skillID == "" || e.Context.System.Application.ApplicationID != skillID {
		return ErrWrongApplication
	}
	if e.Session != nil && e.Session.Application.ApplicationID != "" && e.Session.Application.ApplicationID != skillID {
		return ErrWrongApplication
	}
	if e.Request.Timestamp.IsZero() {
		return ErrStale
	}
	d := now.Sub(e.Request.Timestamp.Time)
	if d > TimestampTolerance || d < -TimestampTolerance {
		return ErrStale
	}
	switch e.Request.Type {
	case TypeLaunch, TypeSessionEnded, TypeException:
	case TypeIntent:
		if e.Request.Intent == nil || e.Request.Intent.Name == "" {
			return ErrMalformed
		}
	default:
		return ErrUnknownType
	}
	return nil
}

// AccessToken returns the account-linking token of the request: context.System.user, or the
// session's user when the context carries none.
func (e Envelope) AccessToken() string {
	if t := e.Context.System.User.AccessToken; t != "" {
		return t
	}
	if e.Session != nil {
		return e.Session.User.AccessToken
	}
	return ""
}

// NewSession reports whether the request opens a session.
func (e Envelope) NewSession() bool { return e.Session != nil && e.Session.New }
