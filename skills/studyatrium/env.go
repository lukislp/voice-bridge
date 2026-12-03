package studyatrium

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sync"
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
	return ports.SkillResponse{Speech: speech, Reprompt: speech}
}

// failed turns a server failure into the skill's answer: a 401 asks to link again and ends
// the session (the core adds the link card), a 403 points at the skill's permissions, anything
// else is "not reachable". The session stays open for the last two.
func (e *env) failed(err error) ports.SkillResponse {
	switch {
	case errors.Is(err, errUnauthorized):
		return ports.SkillResponse{Speech: e.t.ExpiredLink, EndSession: true, Outcome: ports.OutcomeLinkRequired}
	case errors.Is(err, errForbidden):
		r := e.answer(e.t.Forbidden)
		r.Outcome = ports.OutcomePermissionMissing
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
	var out T
	if e.ctx.Err() != nil {
		return out, errUnavailable
	}
	rep, err := e.server.Get(e.ctx, path, query)
	if err := classify(rep, err); err != nil {
		return out, err
	}
	if err := json.Unmarshal(rep.Body, &out); err != nil {
		return out, errUnavailable
	}
	return out, nil
}

// object is a JSON object as the server sends it.
type object = map[string]any

// getObjects GETs a JSON array and returns its objects; other elements are skipped.
func getObjects(e *env, path string, query url.Values) ([]object, error) {
	items, err := get[[]any](e, path, query)
	if err != nil {
		return nil, err
	}
	out := make([]object, 0, len(items))
	for _, it := range items {
		if o, ok := it.(object); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// getObject GETs a JSON object.
func getObject(e *env, path string, query url.Values) (object, error) {
	return get[object](e, path, query)
}

// errPanicked is the failure of a parallel call that panicked.
var errPanicked = errors.New("studyatrium: a parallel call panicked")

// parallel runs the functions concurrently. The first failure cancels the context the others
// see and is returned; nil when every function succeeded.
func (e *env) parallel(fns ...func(*env) error) error {
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	child := *e
	child.ctx = ctx

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fail := func(err error) {
				mu.Lock()
				if first == nil {
					first = err
					cancel()
				}
				mu.Unlock()
			}
			// A panic in one call must not take the function down: the core recovers the
			// skill's own goroutine only, not the ones started here.
			defer func() {
				if r := recover(); r != nil {
					fail(errPanicked)
				}
			}()
			if err := fn(&child); err != nil {
				fail(err)
			}
		}()
	}
	wg.Wait()
	return first
}
