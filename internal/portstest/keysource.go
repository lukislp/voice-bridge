// Package portstest holds the contract tests of the ports (ADR 0001, section 2, rule 7): one
// function per port that every adapter of that port calls from its own tests. A new adapter
// that behaves differently from the others (an empty answer that counts as success, an error
// that quotes a key) fails here, in its own package, instead of in production.
//
// It is a library of test helpers, not part of any binary; only _test.go files import it.
package portstest

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// KeySourceAdapter builds the key source under test around fixed content. The contract only
// ever asks one key type per source and says in advance how many calls it will make, because an
// adapter backed by a script (a fake of a remote service) must know how many answers to serve.
type KeySourceAdapter struct {
	// New returns a source that holds exactly kids (kid to the 32 key bytes) as keys of keyType
	// and serves calls calls of Keys(ctx, keyType). With no kids it holds no key of the type.
	New func(t *testing.T, keyType string, kids map[string][]byte, calls int) ports.KeySource
	// NewMalformed returns a source that holds one key of keyType under kid whose stored value is
	// the text value, which is not a valid key of that type, and serves calls calls.
	NewMalformed func(t *testing.T, keyType, kid, value string, calls int) ports.KeySource
}

// key32 is a TEST ONLY key: 32 bytes starting at seed.
func key32(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = seed + byte(i)
	}
	return k
}

// KeySourceContract runs the contract of ports.KeySource against the adapter: it returns every
// kid of the type verbatim and nothing else, hands out copies, never answers with an empty
// map, tells "no key" apart from "cannot read", refuses what is not a key without quoting it,
// refuses a malformed key type, and is safe for concurrent use.
func KeySourceContract(t *testing.T, a KeySourceAdapter) {
	t.Helper()
	ctx := context.Background()

	t.Run("returns every kid of the type verbatim", func(t *testing.T) {
		want := map[string][]byte{"20261201-1": key32(1), "20261201-2": key32(50)}
		got, err := a.New(t, "token", want, 1).Keys(ctx, "token")
		if err != nil {
			t.Fatalf("Keys: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("got %d keys, want %d", len(got), len(want))
		}
		for kid, k := range want {
			if !bytes.Equal(got[kid], k) {
				t.Errorf("key of kid %s differs", kid)
			}
		}
	})

	t.Run("a successful answer is never empty", func(t *testing.T) {
		got, err := a.New(t, "link", map[string][]byte{"k1": key32(9)}, 1).Keys(ctx, "link")
		if err != nil || len(got) == 0 {
			t.Fatalf("one key held: got %d keys, err %v", len(got), err)
		}
	})

	t.Run("holds no key of the type: ErrNoKeys and no map", func(t *testing.T) {
		got, err := a.New(t, "token", nil, 1).Keys(ctx, "token")
		if !errors.Is(err, ports.ErrNoKeys) {
			t.Fatalf("err = %v, want ports.ErrNoKeys", err)
		}
		if len(got) != 0 {
			t.Fatalf("an error came with %d keys", len(got))
		}
	})

	t.Run("hands out copies the caller may change", func(t *testing.T) {
		s := a.New(t, "token", map[string][]byte{"a": key32(7)}, 2)
		first, err := s.Keys(ctx, "token")
		if err != nil {
			t.Fatal(err)
		}
		for i := range first["a"] {
			first["a"][i] = 0
		}
		first["injected"] = []byte("x")
		second, err := s.Keys(ctx, "token")
		if err != nil {
			t.Fatal(err)
		}
		if len(second) != 1 || !bytes.Equal(second["a"], key32(7)) {
			t.Fatal("changing a returned map or key changed what the next call returns")
		}
	})

	t.Run("refuses a malformed key and never quotes it", func(t *testing.T) {
		good := base64.StdEncoding.EncodeToString(key32(5))
		for name, value := range map[string]string{
			"too short":  base64.StdEncoding.EncodeToString(key32(5)[:31]),
			"too long":   base64.StdEncoding.EncodeToString(append(key32(5), 0)),
			"no padding": strings.TrimRight(good, "="),
			"hex":        strings.Repeat("ab", 32),
			"two keys":   good + good,
		} {
			got, err := a.NewMalformed(t, "token", "k1", value, 1).Keys(ctx, "token")
			if err == nil {
				t.Errorf("%s: accepted", name)
				continue
			}
			if len(got) != 0 {
				t.Errorf("%s: an error came with %d keys", name, len(got))
			}
			if strings.Contains(err.Error(), value) || strings.Contains(err.Error(), good) {
				t.Errorf("%s: the error quotes the stored value", name)
			}
		}
	})

	t.Run("refuses a malformed key type", func(t *testing.T) {
		s := a.New(t, "token", map[string][]byte{"k1": key32(1)}, 1)
		for _, keyType := range []string{"", "Token", "../token", "a_b", "-a", "a--b", strings.Repeat("a", 65)} {
			if got, err := s.Keys(ctx, keyType); err == nil || len(got) != 0 {
				t.Errorf("key type %q: got %d keys, err %v", keyType, len(got), err)
			}
		}
	})

	t.Run("is safe for concurrent use", func(t *testing.T) {
		const n = 8
		s := a.New(t, "token", map[string][]byte{"k1": key32(3)}, n)
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := s.Keys(ctx, "token")
				switch {
				case err != nil:
					errs <- err
				case !bytes.Equal(got["k1"], key32(3)):
					errs <- errors.New("a concurrent call returned the wrong key")
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}
