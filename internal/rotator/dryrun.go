package rotator

import (
	"context"
	"errors"
	"sync"

	"github.com/lukislp/voice-bridge/internal/rotation"
	"github.com/lukislp/voice-bridge/internal/rotationports"
)

// ErrDryRun is what the writer of a dry run answers.
var ErrDryRun = errors.New("rotator: dry run, nothing is written")

// Refusing implements the writing port and refuses every call, recording only the name of the
// call. A dry run is wired with it in place of the real writer, so it cannot change anything
// even if the run's own dry-run check had a bug.
type Refusing struct {
	mu    sync.Mutex
	calls []string
}

var _ rotationports.KeyWriter = (*Refusing)(nil)

func (r *Refusing) record(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
	return ErrDryRun
}

// Calls returns the names of the refused calls.
func (r *Refusing) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// PutKey refuses.
func (r *Refusing) PutKey(context.Context, string, rotation.KeyType, string, []byte) error {
	return r.record("PutKey")
}

// DeleteKey refuses.
func (r *Refusing) DeleteKey(context.Context, string, rotation.KeyType, string) error {
	return r.record("DeleteKey")
}
