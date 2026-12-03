// Package rotationports declares what the rotation tool's application layer (internal/rotator)
// needs from the outside, as interfaces with plain types. Reading and writing are separate
// ports, so a dry run can be wired with the reader and with a writer that refuses every call:
// it cannot mutate, by construction.
//
// It imports the standard library and internal/rotation and nothing else, and it names no
// provider. Randomness is not a port: it is an io.Reader handed in at wiring, as for the bridge.
package rotationports

import (
	"context"
	"errors"
	"time"

	"github.com/lukislp/voice-bridge/internal/rotation"
)

// Clock is the only source of time of the rotator, so tests can fix it.
type Clock interface {
	Now() time.Time
}

// Sleeper waits between the attempts of the read-back, so the application layer does not
// sleep itself and tests do not wait. Sleep returns early with the context's error when the
// context ends.
type Sleeper interface {
	Sleep(ctx context.Context, d time.Duration) error
}

// KeyMetadata lists the key ids of one key type in one region, from metadata only: it never
// reads a key value.
type KeyMetadata interface {
	Kids(ctx context.Context, region string, keyType rotation.KeyType) ([]string, error)
}

// KeyWriter writes and deletes keys. PutKey never overwrites: a kid that exists already is
// ErrKeyExists. DeleteKey of a kid that does not exist succeeds. value is the text a key
// source reads back (standard base64 of 32 bytes).
type KeyWriter interface {
	PutKey(ctx context.Context, region string, keyType rotation.KeyType, kid string, value []byte) error
	DeleteKey(ctx context.Context, region string, keyType rotation.KeyType, kid string) error
}

// ErrKeyExists is returned (possibly wrapped) by PutKey for a kid that exists.
var ErrKeyExists = errors.New("rotationports: the kid exists already")

// Reporter receives the run's findings and actions as they happen. Its texts carry kids and
// times only.
type Reporter interface {
	Report(f rotation.Finding)
}
