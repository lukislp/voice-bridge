package studyatrium

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// reply is a canned answer of the fake server for one path.
type reply struct {
	status int
	header map[string]string
	body   string
	err    error
}

func ok(body string) reply { return reply{status: 200, body: body} }

// okTotal is a 200 of a server that applied the list limit: the body and X-Total-Count.
func okTotal(body, total string) reply {
	return reply{status: 200, body: body, header: map[string]string{"X-Total-Count": total}}
}

// tooLarge is an answer over the bridge's size limit (ports.ErrReplyTooLarge).
var tooLarge = reply{err: ports.ErrReplyTooLarge}

// call is one recorded call to the fake server.
type call struct {
	method string
	path   string
	query  url.Values
	body   string
}

// fakeServer is a ports.ServerClient that records its calls and answers per path. A path
// without a reply answers 404. onCall, when set, runs before the answer (to block or to
// count concurrent calls); it gets the call's context.
type fakeServer struct {
	mu      sync.Mutex
	replies map[string]reply
	// byQuery, when it has the key "<path>?<encoded query>", answers that exact call instead
	// of replies (a call with no query has the key "<path>?").
	byQuery map[string]reply
	calls   []call
	onCall  func(ctx context.Context, path string) error
}

func newServer(replies map[string]reply) *fakeServer { return &fakeServer{replies: replies} }

func (f *fakeServer) do(ctx context.Context, c call) (ports.ServerReply, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	hook := f.onCall
	r, found := f.replies[c.path]
	if q, ok := f.byQuery[c.path+"?"+c.query.Encode()]; ok {
		r, found = q, true
	}
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, c.path); err != nil {
			return ports.ServerReply{}, errors.Join(ports.ErrServerUnreachable, err)
		}
	}
	if !found {
		return ports.ServerReply{Status: 404}, nil
	}
	if r.err != nil {
		return ports.ServerReply{}, errors.Join(ports.ErrServerUnreachable, r.err)
	}
	return ports.ServerReply{Status: r.status, Header: r.header, Body: []byte(r.body)}, nil
}

func (f *fakeServer) Get(ctx context.Context, path string, query url.Values) (ports.ServerReply, error) {
	return f.do(ctx, call{method: "GET", path: path, query: query})
}

func (f *fakeServer) Post(ctx context.Context, path string, body []byte) (ports.ServerReply, error) {
	return f.do(ctx, call{method: "POST", path: path, body: string(body)})
}

// paths returns the paths called, in order.
func (f *fakeServer) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.path
	}
	return out
}

func (f *fakeServer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeServer) first() call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[0]
}

// zone loads a time zone from the embedded database; it panics for an unknown name.
func zone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

var berlin = zone("Europe/Berlin")

// now is the fixed time of most tests: Sunday 2026-08-30 12:00 in Berlin.
var now = time.Date(2026, 8, 30, 12, 0, 0, 0, berlin)

// naive formats a time the way the server sends it: local, without an offset.
func naive(t time.Time) string { return t.Format("2006-01-02T15:04:05") }

// intent builds an intent request of a linked account in Berlin at now.
func intent(name, locale string, slots map[string]string) ports.SkillRequest {
	req := ports.SkillRequest{
		Kind:     ports.KindIntent,
		Intent:   name,
		Locale:   locale,
		Location: berlin,
		Now:      now,
		Linked:   true,
	}
	if slots != nil {
		req.Slots = map[string]ports.Slot{}
		for k, v := range slots {
			req.Slots[k] = ports.Slot{Value: v}
		}
	}
	return req
}

// run handles a request and fails the test on an error.
func run(t *testing.T, req ports.SkillRequest, server ports.ServerClient) ports.SkillResponse {
	t.Helper()
	resp, err := New().Handle(context.Background(), req, server)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	return resp
}

// answerOf is what the skill speaks for an answer: the text and the follow-up question.
func answerOf(speech, followup string) string { return speech + " " + followup }

const (
	followDE = "Sonst noch etwas?"
	followEN = "Anything else?"
)
