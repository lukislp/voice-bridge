package alexa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coralexa "github.com/lukislp/voice-bridge/internal/core/alexa"
	"github.com/lukislp/voice-bridge/internal/voice"
)

type fakeVoice struct {
	out   []byte
	err   error
	calls int
	got   []byte
	ctx   context.Context
}

func (f *fakeVoice) Handle(ctx context.Context, body []byte) ([]byte, error) {
	f.calls++
	f.got = body
	f.ctx = ctx
	return f.out, f.err
}

func post(t *testing.T, h http.Handler, method string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, DefaultPath, body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMethodNotAllowed(t *testing.T) {
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		t.Run(m, func(t *testing.T) {
			f := &fakeVoice{out: []byte("{}")}
			rec := post(t, New(f), m, strings.NewReader("{}"))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want 405", rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != "POST" {
				t.Errorf("Allow = %q, want POST", got)
			}
			if f.calls != 0 {
				t.Errorf("voice called %d times", f.calls)
			}
		})
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestBodyLimit(t *testing.T) {
	tests := []struct {
		name       string
		body       io.Reader
		wantStatus int
		wantCalled bool
	}{
		{"exactly at the limit", strings.NewReader(strings.Repeat("x", coralexa.MaxRequestBytes)), http.StatusOK, true},
		{"one byte over", strings.NewReader(strings.Repeat("x", coralexa.MaxRequestBytes+1)), http.StatusRequestEntityTooLarge, false},
		{"far over", strings.NewReader(strings.Repeat("x", 2*coralexa.MaxRequestBytes)), http.StatusRequestEntityTooLarge, false},
		{"read error", errReader{}, http.StatusRequestEntityTooLarge, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeVoice{out: []byte("{}")}
			rec := post(t, New(f), http.MethodPost, tc.body)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if (f.calls == 1) != tc.wantCalled {
				t.Errorf("voice calls = %d, want called=%v", f.calls, tc.wantCalled)
			}
			if !tc.wantCalled && rec.Body.Len() != 0 {
				t.Errorf("error answer has a body: %q", rec.Body.String())
			}
		})
	}
}

func TestVoiceErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"rejected", voice.ErrRejected, http.StatusForbidden},
		{"wrapped rejected", fmt.Errorf("verify: %w", voice.ErrRejected), http.StatusForbidden},
		{"joined rejected", errors.Join(errors.New("x"), voice.ErrRejected), http.StatusForbidden},
		{"other", errors.New("keys are gone"), http.StatusInternalServerError},
		{"context", context.DeadlineExceeded, http.StatusInternalServerError},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// A secret in the error text and a stale body must never reach the caller.
			f := &fakeVoice{out: []byte(`{"stale":true}`), err: tc.err}
			rec := post(t, New(f), http.MethodPost, strings.NewReader("{}"))
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want empty", rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != "" {
				t.Errorf("content type = %q on an error answer", ct)
			}
		})
	}
}

func TestSuccess(t *testing.T) {
	const response = `{"version":"1.0","response":{"shouldEndSession":true}}`
	f := &fakeVoice{out: []byte(response)}
	rec := post(t, New(f), http.MethodPost, strings.NewReader(`{"request":1}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if rec.Body.String() != response {
		t.Errorf("body = %q", rec.Body.String())
	}
	if string(f.got) != `{"request":1}` {
		t.Errorf("voice got %q", f.got)
	}
	if f.ctx == nil {
		t.Errorf("voice got no context")
	}
}

func TestSuccessWithEmptyBody(t *testing.T) {
	rec := post(t, New(&fakeVoice{}), http.MethodPost, strings.NewReader("{}"))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestRequestContextIsPassedOn(t *testing.T) {
	type key struct{}
	f := &fakeVoice{out: []byte("{}")}
	req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader("{}"))
	req = req.WithContext(context.WithValue(req.Context(), key{}, "v"))
	New(f).ServeHTTP(httptest.NewRecorder(), req)
	if f.ctx == nil || f.ctx.Value(key{}) != "v" {
		t.Errorf("the request context did not reach the voice service")
	}
}
