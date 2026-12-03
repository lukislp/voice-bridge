// Package alexa is the event adapter of the skill function (ADR 0001, sections 8 and 12,
// decision Q10): the runtime adapter hands the Alexa event to the function as the body of a
// POST on its pass-through path, and this handler passes it to the voice use case and writes
// the skill response back. It writes no log.
package alexa

import (
	"context"
	"errors"
	"io"
	"net/http"

	coralexa "github.com/lukislp/voice-bridge/internal/core/alexa"
	"github.com/lukislp/voice-bridge/internal/voice"
)

// DefaultPath is the pass-through path of the Lambda Web Adapter.
const DefaultPath = "/events"

// Voice is the part of the voice service this adapter calls.
type Voice interface {
	Handle(ctx context.Context, body []byte) ([]byte, error)
}

// New returns the handler of the event path.
func New(svc Voice) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, coralexa.MaxRequestBytes+1))
		if err != nil || len(body) > coralexa.MaxRequestBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		out, err := svc.Handle(r.Context(), body)
		switch {
		case errors.Is(err, voice.ErrRejected):
			// No skill response for a request that fails verification (ADR 0001, section 8.2).
			w.WriteHeader(http.StatusForbidden)
			return
		case err != nil:
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(out)
	})
}
