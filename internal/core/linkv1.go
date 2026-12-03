package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
)

// The messages of the link.v1 contract between the bridge and a user's server (ADR 0001,
// sections 6 and 14): the assertion exchange and the version document. The paths come from
// the profile; the member names are the contract's.

// Limits of the link.v1 messages.
const (
	maxAssertionLen = 4096
	maxVersionLen   = 128
)

// ErrContract means a server's answer does not follow the link.v1 contract.
var ErrContract = errors.New("core: server answer does not follow link.v1")

// ValidAssertion reports whether a is a plausible assertion: 1..4096 printable ASCII characters.
func ValidAssertion(a string) bool { return isPrintableASCII(a, maxAssertionLen) }

// ExchangeRequestBody builds the JSON body of the assertion exchange.
func ExchangeRequestBody(clientID, assertion, verifier string) ([]byte, error) {
	if !ValidAssertion(assertion) || !ValidVerifier(verifier) || clientID == "" {
		return nil, ErrBadTokenContent
	}
	return json.Marshal(struct {
		ClientID     string `json:"clientId"`
		Assertion    string `json:"assertion"`
		CodeVerifier string `json:"codeVerifier"`
	}{clientID, assertion, verifier})
}

// ExchangeReply is what the assertion exchange returns: the user's id on the server and the
// new API key of this link.
type ExchangeReply struct {
	UserID string
	APIKey string
}

// ParseExchangeReply reads the answer of the assertion exchange: a JSON object with
// "userId" (a positive integer or a string) and "apiKey" (a string). Other members are
// ignored; the server may add some.
func ParseExchangeReply(body []byte) (ExchangeReply, error) {
	var p struct {
		UserID json.RawMessage `json:"userId"`
		APIKey *string         `json:"apiKey"`
	}
	if err := decodeObject(body, &p); err != nil || p.APIKey == nil || len(p.UserID) == 0 {
		return ExchangeReply{}, ErrContract
	}
	id, ok := userIDOf(p.UserID)
	if !ok || !isPrintableASCII(*p.APIKey, maxAPIKeyLen) {
		return ExchangeReply{}, ErrContract
	}
	return ExchangeReply{UserID: id, APIKey: *p.APIKey}, nil
}

// userIDOf accepts a positive JSON integer or a non-empty printable string.
func userIDOf(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, isPrintableASCII(s, maxUserIDLen)
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return "", false
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil || v <= 0 {
		return "", false
	}
	return strconv.FormatInt(v, 10), true
}

// VersionReply is the version document of a server.
type VersionReply struct {
	// Version is the server's version string; its presence proves that a server of the
	// contract answers.
	Version string
	// TimeZone is the server's IANA time zone, or "" when the server does not report a
	// well-formed one.
	TimeZone string
}

// ParseVersionReply reads the version document: a JSON object with a non-empty string
// "version" and, optionally, a string "timeZone". A malformed time zone is dropped, not an
// error: the profile's default zone applies then.
func ParseVersionReply(body []byte) (VersionReply, error) {
	var p struct {
		Version  *string         `json:"version"`
		TimeZone json.RawMessage `json:"timeZone"`
	}
	if err := decodeObject(body, &p); err != nil || p.Version == nil || *p.Version == "" || len(*p.Version) > maxVersionLen {
		return VersionReply{}, ErrContract
	}
	r := VersionReply{Version: *p.Version}
	var tz string
	if len(p.TimeZone) > 0 && json.Unmarshal(p.TimeZone, &tz) == nil && ValidTimeZoneName(tz) {
		r.TimeZone = tz
	}
	return r, nil
}

// decodeObject decodes one JSON object and nothing after it.
func decodeObject(body []byte, dst any) error {
	if !decodeSingleObject(body, dst, false) {
		return ErrContract
	}
	return nil
}

// decodeSingleObject decodes exactly one JSON object from data into dst, with nothing but
// white space after it. With strict, members dst does not know are refused.
func decodeSingleObject(data []byte, dst any, strict bool) bool {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		return false
	}
	return dec.InputOffset() == int64(len(trimmed))
}
