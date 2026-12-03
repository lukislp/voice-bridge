package core

import (
	"encoding/base64"
	"fmt"
	"io"
)

// redacted stands in for a secret value in every printed form.
const redacted = "[redacted]"

// b64 is base64url without padding, the encoding of every token and PKCE value.
var b64 = base64.RawURLEncoding

func encodeB64(b []byte) string { return b64.EncodeToString(b) }

// decodeB64 decodes strict base64url without padding of at most maxChars characters.
func decodeB64(s string, maxChars int) ([]byte, bool) {
	if s == "" || len(s) > maxChars {
		return nil, false
	}
	out, err := b64.Strict().DecodeString(s)
	if err != nil {
		return nil, false
	}
	return out, true
}

// isIdent reports whether s is 1..maxLen ASCII letters, digits, '_' or '-'.
func isIdent(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// isPrintableASCII reports whether s is 1..maxLen characters from '!' to '~': no space,
// no control character, nothing outside ASCII. Such a value is safe in a header and in a
// query string once encoded.
func isPrintableASCII(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '!' || s[i] > '~' {
			return false
		}
	}
	return true
}

// writeRedacted writes a description that has already been redacted to a fmt.State.
func writeRedacted(f fmt.State, s string) { _, _ = io.WriteString(f, s) }
