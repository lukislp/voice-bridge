package core

import (
	"crypto/sha256"
	"crypto/subtle"
)

// PKCE (RFC 7636) with the S256 method only. The bridge checks it twice: toward the
// assistant, which sends a code_challenge at authorize and the code_verifier at the token
// endpoint, and toward the user's server, where the bridge is the client and derives its
// verifier from the sealed link state (Sealer.ServerVerifier).

// PKCEMethodS256 is the only challenge method the bridge accepts.
const PKCEMethodS256 = "S256"

// challengeLen is the length of an S256 challenge: base64url of 32 bytes without padding.
const challengeLen = 43

// Verifier length limits of RFC 7636, section 4.1.
const (
	minVerifierLen = 43
	maxVerifierLen = 128
)

// S256 returns the S256 challenge of verifier: base64url(SHA-256(ASCII(verifier))).
func S256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return encodeB64(sum[:])
}

// ValidChallenge reports whether c has the shape of an S256 challenge: 43 base64url
// characters that decode to 32 bytes.
func ValidChallenge(c string) bool {
	if len(c) != challengeLen {
		return false
	}
	b, ok := decodeB64(c, challengeLen)
	return ok && len(b) == sha256.Size
}

// NormalizeChallenge brings a code_challenge as an assistant sends it into the canonical form
// of RFC 7636 (base64url, no padding) and reports whether the result is a valid S256 challenge.
// It accepts the standard base64 alphabet and one trailing "=" as well: both encode the same 32
// bytes, so the later VerifyS256 against the verifier is exactly as strict as before.
func NormalizeChallenge(c string) (string, bool) {
	if len(c) == challengeLen+1 && c[challengeLen] == '=' {
		c = c[:challengeLen]
	}
	b := []byte(c)
	for i, ch := range b {
		switch ch {
		case '+':
			b[i] = '-'
		case '/':
			b[i] = '_'
		}
	}
	n := string(b)
	return n, ValidChallenge(n)
}

// ValidAssistantState reports whether the assistant's state parameter can be sealed and echoed:
// 1 to maxAssistantState characters of printable ASCII, the space included. A space is what a
// literal "+" in a query string decodes to; echoing it back encodes it as "+" again, so the
// assistant receives its state unchanged.
func ValidAssistantState(s string) bool {
	if s == "" || len(s) > maxAssistantState {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// ValidVerifier reports whether v is a code verifier of RFC 7636: 43..128 characters of
// [A-Z] / [a-z] / [0-9] / "-" / "." / "_" / "~".
func ValidVerifier(v string) bool {
	if len(v) < minVerifierLen || len(v) > maxVerifierLen {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-', c == '.', c == '_', c == '~':
		default:
			return false
		}
	}
	return true
}

// VerifyS256 reports whether verifier is valid and its S256 challenge equals challenge. The
// comparison runs in constant time.
func VerifyS256(verifier, challenge string) bool {
	if !ValidVerifier(verifier) || !ValidChallenge(challenge) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(S256(verifier)), []byte(challenge)) == 1
}
