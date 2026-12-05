package studyatrium

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

// How a call to the server failed, in the terms the skill answers with.
var (
	// errUnavailable: no usable answer (transport error, 5xx, any other non-2xx, bad JSON).
	errUnavailable = errors.New("studyatrium: server not available")
	// errUnauthorized: the server rejected the link (401).
	errUnauthorized = errors.New("studyatrium: link rejected")
	// errForbidden: the server refused the scope (403).
	errForbidden = errors.New("studyatrium: permission missing")
	// errTooLarge: the server answered with more than the bridge reads (ports.ErrReplyTooLarge):
	// an older server that ignores the list limits, with a large account.
	errTooLarge = errors.New("studyatrium: server reply too large")
)

// env is everything a handler needs for one request.
type env struct {
	ctx    context.Context
	req    ports.SkillRequest
	server ports.ServerClient
	t      *texts.Texts
	loc    *time.Location
	now    time.Time // req.Now in the server's time zone
}

// answer speaks an answer followed by the follow-up question and keeps the session open, so a
// second question does not need the skill to be opened again.
func (e *env) answer(speech string) ports.SkillResponse {
	return ports.SkillResponse{
		Speech:   speech + " " + e.t.FollowupReprompt,
		Reprompt: e.t.FollowupReprompt,
	}
}

// ask speaks a question and repeats it as the reprompt; the session stays open.
func (e *env) ask(speech string) ports.SkillResponse {
	return e.askWith(speech, speech)
}

// askWith speaks a question with a shorter reprompt of its own; the session stays open.
func (e *env) askWith(speech, reprompt string) ports.SkillResponse {
	return ports.SkillResponse{Speech: speech, Reprompt: reprompt}
}

// unlinkedHelp answers a request without an account link that wants to know what the skill
// does: what it is for, and that it needs the link (the core adds the linking card).
func (e *env) unlinkedHelp() ports.SkillResponse {
	return ports.SkillResponse{Speech: e.t.HelpUnlinked, EndSession: true, Outcome: ports.OutcomeLinkRequired}
}

// failed turns a server failure into the skill's answer: a 401 asks to link again and ends
// the session (the core adds the link card), a 403 points at the skill's permissions, an answer
// over the size limit says so (the server is there, so "not reachable" would be untrue), anything
// else is "not reachable". The session stays open for all but the first.
func (e *env) failed(err error) ports.SkillResponse {
	switch {
	case errors.Is(err, errUnauthorized):
		return ports.SkillResponse{Speech: e.t.ExpiredLink, EndSession: true, Outcome: ports.OutcomeLinkRequired}
	case errors.Is(err, errForbidden):
		r := e.answer(e.t.Forbidden)
		r.Outcome = ports.OutcomePermissionMissing
		return r
	case errors.Is(err, errTooLarge):
		r := e.answer(e.t.TooMuchData)
		r.Outcome = ports.OutcomeUnavailable
		return r
	default:
		r := e.answer(e.t.Unreachable)
		r.Outcome = ports.OutcomeUnavailable
		return r
	}
}

// classify maps a server reply or transport error to nil or one of the failures above.
func classify(rep ports.ServerReply, err error) error {
	switch {
	case errors.Is(err, ports.ErrReplyTooLarge):
		return errTooLarge
	case err != nil:
		return errUnavailable
	case rep.Status == ports.StatusUnauthorized:
		return errUnauthorized
	case rep.Status == ports.StatusForbidden:
		return errForbidden
	case rep.Status < 200 || rep.Status > 299:
		return errUnavailable
	}
	return nil
}

// get calls the server with GET and decodes the JSON answer into a T.
func get[T any](e *env, path string, query url.Values) (T, error) {
	out, _, err := getWithReply[T](e, path, query)
	return out, err
}

// getWithReply is get that also hands back the reply, for its headers.
func getWithReply[T any](e *env, path string, query url.Values) (T, ports.ServerReply, error) {
	var out T
	if e.ctx.Err() != nil {
		return out, ports.ServerReply{}, errUnavailable
	}
	rep, err := e.server.Get(e.ctx, path, query)
	if err := classify(rep, err); err != nil {
		return out, rep, err
	}
	if err := json.Unmarshal(rep.Body, &out); err != nil {
		return out, rep, errUnavailable
	}
	return out, rep, nil
}

// object is a JSON object as the server sends it.
type object = map[string]any

// getObjects GETs a JSON array and returns its objects; other elements are skipped.
func getObjects(e *env, path string, query url.Values) ([]object, error) {
	objects, _, err := getPage(e, path, query)
	return objects, err
}

// totalCountHeader is the header in which StudyAtrium answers a list request with a limit with
// the number of items that matched before the limit (docs/ARCHITECTURE.md "List limits").
const totalCountHeader = "X-Total-Count"

// getPage GETs a JSON array of objects that the query may have limited with limit=, and returns
// its objects and how many matched in all: the X-Total-Count header of a server that applied the
// limit, else the length of the array (a server that ignores the parameter sends the whole list,
// which is then its own total). A header that is not a count at least as large as the array is
// a failure: a wrong number must not be spoken.
func getPage(e *env, path string, query url.Values) ([]object, int, error) {
	items, rep, err := getWithReply[[]any](e, path, query)
	if err != nil {
		return nil, 0, err
	}
	out := make([]object, 0, len(items))
	for _, it := range items {
		if o, ok := it.(object); ok {
			out = append(out, o)
		}
	}
	raw := rep.HeaderValue(totalCountHeader)
	if raw == "" {
		return out, len(out), nil
	}
	total, convErr := strconv.Atoi(strings.TrimSpace(raw))
	if convErr != nil || total < len(items) {
		return nil, 0, errUnavailable
	}
	return out, total, nil
}

// getObject GETs a JSON object.
func getObject(e *env, path string, query url.Values) (object, error) {
	return get[object](e, path, query)
}
