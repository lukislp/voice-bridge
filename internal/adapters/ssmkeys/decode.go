package ssmkeys

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// keyFormat says how the value of a key type is stored and decoded.
type keyFormat int

const (
	// formatSymmetric: standard base64 of exactly 32 bytes (`openssl rand -base64 32`).
	formatSymmetric keyFormat = iota + 1
	// formatOpaque: text handed over byte for byte (the Alexa client secret), 1 byte to 16 KiB.
	formatOpaque
)

// keyTypes are the key types of the naming scheme (docs/ops/aws-setup.md,
// section 4, and ADR 0001, section 4) and the format of each. A type that is not listed here cannot be
// configured, so a typo in VB_KEY_TYPES fails at start, not at the first read.
var keyTypes = map[string]keyFormat{
	"link":          formatSymmetric,
	"token":         formatSymmetric,
	"client-secret": formatOpaque,
}

const (
	// symmetricKeyLen is core.KeyLen. A test pins the two together.
	symmetricKeyLen = 32
	// A base64 encoding of 32 bytes is 44 characters with one '='.
	symmetricEncodedLen = 44
	// maxOpaqueBytes bounds a client secret, as the env and file key sources do.
	maxOpaqueBytes = 16 << 10
)

// secretValue holds the raw JSON string literal of a parameter value, as bytes,
// so that it can be zeroed. Unmarshal hands UnmarshalJSON a slice of the
// response buffer; the copy made here is the only one outside it.
type secretValue []byte

// UnmarshalJSON keeps a copy of the literal. The parse of its content happens
// in decodeValue, so that a bad value is reported as a bad key, not as bad JSON.
func (v *secretValue) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '"' {
		if string(b) == "null" {
			*v = nil
			return nil
		}
		return errMalformed // a number, a bool, an object: not what the service sends
	}
	*v = append((*v)[:0], b...)
	return nil
}

// GoString and String keep a stray format verb from printing a value.
func (secretValue) String() string   { return "[redacted]" }
func (secretValue) GoString() string { return "[redacted]" }

// rawParameter is the part of a Parameter object the adapter reads. Every other
// field is ignored on purpose: the service may add fields.
type rawParameter struct {
	Name  string      `json:"Name"`
	Type  string      `json:"Type"`
	Value secretValue `json:"Value"`
}

type rawPage struct {
	Parameters []rawParameter `json:"Parameters"`
	NextToken  string         `json:"NextToken"`
}

// Bound of the opaque NextToken; the documentation gives no size.
const maxTokenLen = 4096

// errMalformed is the only text a JSON failure leaves: the standard library's
// own messages can quote a byte of the input, which here may be part of a key.
var errMalformed = errors.New("the answer is not the expected JSON")

// parsePage parses a 200 answer. On success the caller owns the values of the
// returned parameters and must zero them (wipePage). On failure every value
// that was read is zeroed already.
func parsePage(body []byte) (rawPage, error) {
	var page rawPage
	if err := json.Unmarshal(body, &page); err != nil {
		wipePage(&page)
		return rawPage{}, errMalformed
	}
	if len(page.NextToken) > maxTokenLen || strings.ContainsFunc(page.NextToken, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		wipePage(&page)
		return rawPage{}, errors.New("the continuation token is not acceptable")
	}
	return page, nil
}

func wipePage(p *rawPage) {
	for i := range p.Parameters {
		zero(p.Parameters[i].Value)
		p.Parameters[i].Value = nil
	}
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// unquoteASCII decodes a JSON string literal into bytes. Only ASCII is accepted:
// a key is base64 or ASCII text, so anything else is wrong anyway, and refusing it
// avoids UTF-16 surrogate handling on secret data.
func unquoteASCII(lit []byte) ([]byte, error) {
	if len(lit) < 2 || lit[0] != '"' || lit[len(lit)-1] != '"' {
		return nil, errors.New("the value is not a string")
	}
	in := lit[1 : len(lit)-1]
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case c == '\\':
			i++
			if i >= len(in) {
				zero(out)
				return nil, errors.New("the value has a bad escape")
			}
			switch in[i] {
			case '"', '\\', '/':
				out = append(out, in[i])
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'u':
				if i+4 >= len(in) {
					zero(out)
					return nil, errors.New("the value has a bad escape")
				}
				var v int
				for _, h := range in[i+1 : i+5] {
					d, ok := hexDigit(h)
					if !ok {
						zero(out)
						return nil, errors.New("the value has a bad escape")
					}
					v = v<<4 | d
				}
				if v >= 0x80 {
					zero(out)
					return nil, errors.New("the value has a character outside ASCII")
				}
				out = append(out, byte(v))
				i += 4
			default:
				zero(out)
				return nil, errors.New("the value has a bad escape")
			}
		case c < 0x20 || c >= 0x80:
			zero(out)
			return nil, errors.New("the value has a control or non-ASCII character")
		default:
			out = append(out, c)
		}
	}
	return out, nil
}

func hexDigit(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

// decodeValue turns the raw literal of a parameter value into key bytes of the
// given format. The returned slice is a fresh copy; every temporary buffer is
// zeroed. The error never contains the value.
func decodeValue(lit []byte, format keyFormat) ([]byte, error) {
	text, err := unquoteASCII(lit)
	if err != nil {
		return nil, err
	}
	defer zero(text)
	switch format {
	case formatSymmetric:
		return decodeSymmetric(text)
	case formatOpaque:
		return decodeOpaque(text)
	default:
		return nil, errors.New("unknown key format")
	}
}

// decodeSymmetric accepts exactly standard base64 (alphabet A-Za-z0-9+/, '='
// padding, no line breaks, no whitespace) of 32 bytes. The one tolerance is a
// single trailing "\n" or "\r\n", because `openssl rand -base64 32` ends with
// a newline and an editor or `--value file://` can keep it even though the runbook
// strips it with `tr -d '\n'`. Nothing else is tolerated: not URL-safe base64,
// not missing padding, not spaces, not an interior newline, not a second
// trailing newline, not non-zero padding bits.
func decodeSymmetric(text []byte) ([]byte, error) {
	switch {
	case bytes.HasSuffix(text, []byte("\r\n")):
		text = text[:len(text)-2]
	case bytes.HasSuffix(text, []byte("\n")):
		text = text[:len(text)-1]
	}
	if len(text) != symmetricEncodedLen {
		return nil, fmt.Errorf("the value is not the base64 of %d bytes", symmetricKeyLen)
	}
	for _, c := range text {
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
		if !ok {
			return nil, fmt.Errorf("the value is not the base64 of %d bytes", symmetricKeyLen)
		}
	}
	enc := base64.StdEncoding.Strict()
	buf := make([]byte, enc.DecodedLen(len(text)))
	defer zero(buf)
	n, err := enc.Decode(buf, text)
	if err != nil || n != symmetricKeyLen {
		return nil, fmt.Errorf("the value is not the base64 of %d bytes", symmetricKeyLen)
	}
	key := make([]byte, symmetricKeyLen)
	copy(key, buf[:n])
	return key, nil
}

// decodeOpaque hands a text key (the client secret) over byte for byte: not empty and at most
// maxOpaqueBytes, the same rule as the env and file key sources. One trailing line feed (or CR LF),
// which `aws ssm put-parameter --value file://` can keep, is dropped, as the file source does.
func decodeOpaque(text []byte) ([]byte, error) {
	switch {
	case bytes.HasSuffix(text, []byte("\r\n")):
		text = text[:len(text)-2]
	case bytes.HasSuffix(text, []byte("\n")):
		text = text[:len(text)-1]
	}
	if len(text) == 0 || len(text) > maxOpaqueBytes {
		return nil, errors.New("the value is empty or longer than 16 KiB")
	}
	out := make([]byte, len(text))
	copy(out, text)
	return out, nil
}
