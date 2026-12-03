package core

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"
)

// Purpose says what a key ring is for. Rings of different purposes never mix: every function
// that takes a ring checks its purpose, so a token key cannot be passed where a link key is
// expected.
type Purpose string

// The purposes of ADR 0001, section 4.
const (
	// PurposeLink seals link states and authorization codes and derives the PKCE verifier
	// toward the user's server (two HKDF subkeys per kid).
	PurposeLink Purpose = "link"
	// PurposeToken seals access and refresh tokens.
	PurposeToken Purpose = "token"
)

// KeyLen is the length in bytes of every ring key.
const KeyLen = 32

// maxKIDLen bounds a kid: it appears between dots in every token.
const maxKIDLen = 16

// Errors of key handling. None of them contains key material.
var (
	// ErrKeyRing means a key ring could not be built from the given keys.
	ErrKeyRing = errors.New("core: invalid key ring")
	// ErrWrongPurpose means a key ring of another purpose (or none) was passed.
	ErrWrongPurpose = errors.New("core: key ring has the wrong purpose")
)

// KeyRing holds the keys of one purpose, addressed by key id (kid). One kid is current at a
// given time and seals new tokens (SelectKID: the highest kid that is active by then); every
// kid in the ring opens, which is how a rotation overlaps. A KeyRing is immutable after
// NewKeyRing and safe for concurrent use.
type KeyRing struct {
	purpose    Purpose
	activeFrom map[string]time.Time
	keys       map[string][]byte
}

// NewKeyRing builds a ring. Every kid must be 1..16 ASCII letters, digits, '_' or '-', and
// must not look like a date prefix without being one (ParseKID); every key must be exactly
// KeyLen bytes. The key bytes are copied.
func NewKeyRing(purpose Purpose, keys map[string][]byte) (*KeyRing, error) {
	switch purpose {
	case PurposeLink, PurposeToken:
	default:
		return nil, fmt.Errorf("%w: unknown purpose", ErrKeyRing)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: no keys", ErrKeyRing)
	}
	own := make(map[string][]byte, len(keys))
	from := make(map[string]time.Time, len(keys))
	for kid, key := range keys {
		if !isIdent(kid, maxKIDLen) {
			return nil, fmt.Errorf("%w: a key id is not 1..%d characters of letters, digits, '_' or '-'", ErrKeyRing, maxKIDLen)
		}
		at, err := ParseKID(kid)
		if err != nil {
			return nil, err
		}
		if len(key) != KeyLen {
			return nil, fmt.Errorf("%w: key %q is not %d bytes", ErrKeyRing, kid, KeyLen)
		}
		own[kid] = append([]byte(nil), key...)
		from[kid] = at
	}
	return &KeyRing{purpose: purpose, activeFrom: from, keys: own}, nil
}

// Purpose returns what the ring is for.
func (r *KeyRing) Purpose() Purpose { return r.purpose }

// CurrentKID returns the kid that seals at now: the highest active kid, or the lowest one
// when none is active yet (SelectKID).
func (r *KeyRing) CurrentKID(now time.Time) string {
	kid, _ := SelectKID(r.activeFrom, now) // a ring is never empty
	return kid
}

// KIDs returns the kids of the ring in sorted order.
func (r *KeyRing) KIDs() []string {
	kids := make([]string, 0, len(r.keys))
	for kid := range r.keys {
		kids = append(kids, kid)
	}
	sort.Strings(kids)
	return kids
}

// expect returns ErrWrongPurpose unless the ring is for purpose.
func (r *KeyRing) expect(purpose Purpose) error {
	if r == nil || r.purpose != purpose {
		return ErrWrongPurpose
	}
	return nil
}

// String describes the ring without key bytes.
func (r *KeyRing) String() string {
	if r == nil {
		return "core.KeyRing(nil)"
	}
	return fmt.Sprintf("core.KeyRing{purpose=%s kids=%v keys=%s}", r.purpose, r.KIDs(), redacted)
}

// GoString is String, for %#v.
func (r *KeyRing) GoString() string { return r.String() }

// Format prints String for every verb.
func (r *KeyRing) Format(f fmt.State, _ rune) { writeRedacted(f, r.String()) }

// LogValue returns the description for log/slog.
func (r *KeyRing) LogValue() slog.Value { return slog.StringValue(r.String()) }
