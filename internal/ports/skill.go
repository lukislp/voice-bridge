package ports

import (
	"context"
	"net/url"
	"time"
)

// The Skill port (ADR 0001, section 2): how an app's skill plugs into the generic core. The
// core has verified the request, opened the access token and resolved the locale before a
// skill runs; the skill sees no token, no API key and no server address. It reaches the
// user's server only through ServerClient.

// RequestKind is the kind of an assistant request, in neutral terms.
type RequestKind string

// The request kinds a skill handles.
const (
	// KindLaunch opens the skill without an intent.
	KindLaunch RequestKind = "launch"
	// KindIntent carries an intent.
	KindIntent RequestKind = "intent"
)

// Slot is one slot of an intent.
type Slot struct {
	// Value is what the user said, as the assistant heard it.
	Value string
	// ResolvedID and ResolvedName are the canonical value the assistant matched against the
	// slot type's values (entity resolution), or "" when it matched none.
	ResolvedID   string
	ResolvedName string
}

// SkillRequest is one request for a skill.
type SkillRequest struct {
	// Kind is the kind of request.
	Kind RequestKind
	// Intent is the intent name for KindIntent.
	Intent string
	// Slots are the intent's slots by name.
	Slots map[string]Slot
	// Locale is the resolved locale, one of the profile's supported locales.
	Locale string
	// Location is the time zone of the user's server.
	Location *time.Location
	// Now is the current time.
	Now time.Time
	// NewSession reports whether the request opens a session.
	NewSession bool
	// Linked reports whether the request carries a valid account link. A request without one
	// reaches the skill only for an intent the skill declared link-free (Skill.LinkFree), with
	// a ServerClient that refuses every call and the profile's default time zone.
	Linked bool
}

// SlotValue returns the spoken value of a slot, or "".
func (r SkillRequest) SlotValue(name string) string { return r.Slots[name].Value }

// Outcome is the typed result of a skill request beyond its speech.
type Outcome string

// The outcomes a skill may return.
const (
	// OutcomeAnswer is an ordinary answer.
	OutcomeAnswer Outcome = ""
	// OutcomeLinkRequired means the server refused the link (401): the core adds the
	// assistant's account-linking card and ends the session.
	OutcomeLinkRequired Outcome = "link_required"
	// OutcomePermissionMissing means the server refused a scope (403).
	OutcomePermissionMissing Outcome = "permission_missing"
	// OutcomeUnavailable means the server could not be reached or failed.
	OutcomeUnavailable Outcome = "unavailable"
)

// Card is a simple card shown in the assistant's app.
type Card struct {
	Title   string
	Content string
}

// SkillResponse is a skill's answer.
type SkillResponse struct {
	// Speech is spoken to the user.
	Speech string
	// Reprompt, when set, keeps the session open and is spoken if the user stays silent.
	Reprompt string
	// Card is an optional simple card.
	Card *Card
	// EndSession closes the session.
	EndSession bool
	// Outcome is the typed result.
	Outcome Outcome
}

// Notice names a text the core needs from a skill without running an intent.
type Notice string

// The notices.
const (
	// NoticeLinkRequired is spoken with the account-linking card when a request carries no
	// valid link.
	NoticeLinkRequired Notice = "link_required"
	// NoticeUnavailable is spoken when the bridge itself cannot serve the request (keys
	// unavailable, the skill failed).
	NoticeUnavailable Notice = "unavailable"
)

// ServerReply statuses a skill commonly maps to outcomes.
const (
	StatusUnauthorized = 401
	StatusForbidden    = 403
)

// ServerClient calls the linked user's server on behalf of a skill. Paths are relative
// (core.ValidServerPath); the core adds the origin and the API key from the opened token and
// applies the guards of the Upstream port. Every status comes back as a ServerReply; an error
// wrapping ErrServerUnreachable means no usable answer.
type ServerClient interface {
	Get(ctx context.Context, path string, query url.Values) (ServerReply, error)
	Post(ctx context.Context, path string, jsonBody []byte) (ServerReply, error)
}

// Skill is an app's skill.
type Skill interface {
	// Handle answers one request. It returns an error only for a bug; every server outcome
	// is a SkillResponse with an Outcome.
	Handle(ctx context.Context, req SkillRequest, server ServerClient) (SkillResponse, error)
	// Notice returns the text of a notice in a locale (one of the profile's supported ones).
	Notice(locale string, n Notice) string
	// LinkFree reports whether the skill answers an intent without the user's server (help,
	// stop, cancel and the like). The core then runs it even when the request has no valid
	// account link, as the assistant requires for intents that need no authentication.
	LinkFree(intent string) bool
}
