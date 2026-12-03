package core

import (
	"bytes"
	"crypto/sha256"
	"testing"
	"time"
)

// epoch is the fixed time of the tests.
var epoch = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// testInstance is the instance of the tests.
var testInstance = Instance{AppID: "testapp", SkillID: "amzn1.ask.skill.test"}

// counter is a deterministic random source: 1, 2, 3, ...
type counter struct{ n byte }

func (c *counter) Read(p []byte) (int, error) {
	for i := range p {
		c.n++
		p[i] = c.n
	}
	return len(p), nil
}

// failingReader is a random source that fails.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, bytes.ErrTooLarge }

// key returns a 32-byte key filled with b.
func key(b byte) []byte { return bytes.Repeat([]byte{b}, KeyLen) }

func mustRing(t *testing.T, p Purpose, keys map[string][]byte) *KeyRing {
	t.Helper()
	r, err := NewKeyRing(p, keys)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// testSealer returns a sealer with link kid "l1" and token kid "t1".
func testSealer(t *testing.T) *Sealer {
	t.Helper()
	return sealerFor(t, testInstance, map[string][]byte{"l1": key(1)}, map[string][]byte{"t1": key(2)})
}

func sealerFor(t *testing.T, in Instance, link, token map[string][]byte) *Sealer {
	t.Helper()
	var lr, tr *KeyRing
	if link != nil {
		lr = mustRing(t, PurposeLink, link)
	}
	if token != nil {
		tr = mustRing(t, PurposeToken, token)
	}
	s, err := NewSealer(in, lr, tr)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustOrigin(t *testing.T, s string) Origin {
	t.Helper()
	o, err := ParseOrigin(s)
	if err != nil {
		t.Fatalf("ParseOrigin(%q): %v", s, err)
	}
	return o
}

func testLink(t *testing.T) Link {
	t.Helper()
	return Link{APIKey: "sk_live_0123456789abcdef", Origin: mustOrigin(t, "https://study.example.org"), UserID: "42", TimeZone: "Europe/Berlin"}
}

// testChallenge is the S256 challenge of testVerifier.
const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

var testChallenge = S256(testVerifier)

// testBinding is the browser binding digest of the tests.
var testBinding = sha256.Sum256([]byte("browser binding"))
