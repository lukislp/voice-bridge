package core

import (
	"crypto/sha256"
	"crypto/subtle"
	"io"
)

// The browser binding of a link state. The 303 to the user's server carries the sealed state
// in its URL, and anyone could hand that URL to someone else: a victim who opens it and signs
// in on their own server would link the attacker's assistant account to the victim's server.
// So the browser that typed the address gets a random cookie, the state carries its SHA-256,
// and the callback accepts the state only together with that cookie. Still stateless: the
// bridge keeps nothing, the browser holds the value.

// bindingLen is the number of random bytes of a binding cookie.
const bindingLen = 32

// bindingCookieChars is the length of a binding cookie value: base64url of 32 bytes.
const bindingCookieChars = 43

// NewBrowserBinding draws a binding: the cookie value for the browser (base64url of 32 random
// bytes) and its SHA-256 for the link state.
func NewBrowserBinding(rnd io.Reader) (cookie string, digest [sha256.Size]byte, err error) {
	b := make([]byte, bindingLen)
	if _, err := io.ReadFull(rnd, b); err != nil {
		return "", digest, ErrNoRandomness
	}
	return encodeB64(b), sha256.Sum256(b), nil
}

// BindingMatches reports whether cookie is the binding whose digest a link state holds. It
// compares in constant time; a malformed cookie or an empty digest never matches.
func BindingMatches(digest [sha256.Size]byte, cookie string) bool {
	if digest == [sha256.Size]byte{} || len(cookie) != bindingCookieChars {
		return false
	}
	b, ok := decodeB64(cookie, bindingCookieChars)
	if !ok || len(b) != bindingLen {
		return false
	}
	sum := sha256.Sum256(b)
	return subtle.ConstantTimeCompare(sum[:], digest[:]) == 1
}
