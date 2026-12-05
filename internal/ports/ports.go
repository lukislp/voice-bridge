// Package ports declares the interfaces the application layers (internal/linking,
// internal/voice), the adapters and the skills meet at, and the plain types those interfaces
// use. It holds no behaviour beyond trivial helpers, does no I/O, and imports only the
// standard library and the core.
//
// An adapter implements a port; an application layer calls it; neither imports the other. A
// skill (skills/<app>) implements Skill and calls ServerClient; it sees no token, no API key
// and no server address. Randomness is not a port: it is an io.Reader handed to the code that
// needs it (crypto/rand.Reader in production), so a test can supply a fixed one.
package ports

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
)

// Clock is the only source of time for the application layers, so tests can fix it.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
}

// Key type names. A key source addresses one kind of key by its type name; the
// infrastructure grants a function access by the same names (ADR 0001, section 4:
// /voice-bridge/<app>/{link,token,client-secret}/<kid>).
const (
	// KeyTypeLink seals link states and codes and derives the PKCE verifier (32 bytes).
	KeyTypeLink = "link"
	// KeyTypeToken seals access and refresh tokens (32 bytes).
	KeyTypeToken = "token"
	// KeyTypeClientSecret is the assistant's client secret at the token endpoint (text).
	KeyTypeClientSecret = "client-secret"
)

// ValidKeyType reports whether s is a well-formed key type name: 1..64 characters of
// lower-case letters, digits and single hyphens between them.
func ValidKeyType(s string) bool {
	if s == "" || len(s) > 64 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && s[i-1] != '-':
		default:
			return false
		}
	}
	return true
}

// ErrNoKeys is returned (possibly wrapped) by a KeySource that holds no key of the requested
// type. It is a different failure from "the store could not be reached".
var ErrNoKeys = errors.New("ports: no keys of this type")

// KeySource hands out the key material of one key type as a map from kid to key bytes. An
// implementation validates what it returns, never includes key bytes in an error, never logs
// key material, returns an error wrapping ErrNoKeys when it holds no key of the type (an empty
// map is never a successful answer), and is safe for concurrent use.
type KeySource interface {
	Keys(ctx context.Context, keyType string) (map[string][]byte, error)
}

// KeySet is what the application layers need from the keys: the sealer of the instance and,
// for the token endpoint, the client secrets. A field the function's role may not read is nil.
type KeySet struct {
	Sealer        *core.Sealer
	ClientSecrets *core.ClientSecrets
}

// ErrKeysUnavailable means the keys could not be loaded. The caller answers with a server
// error (5xx), never with a verdict on the token.
var ErrKeysUnavailable = errors.New("ports: keys unavailable")

// Keys hands out the current KeySet. An implementation loads the rings from a KeySource,
// caches them and picks up new kids on its own schedule; a failure wraps ErrKeysUnavailable.
type Keys interface {
	KeySet(ctx context.Context) (KeySet, error)
}

// Resolver looks up the addresses of a host name. The guarded HTTP client checks every
// address it returns (core.CheckAddr) before it dials one.
type Resolver interface {
	LookupNetIP(ctx context.Context, host string) ([]netip.Addr, error)
}

// Errors of a call to a user's server.
var (
	// ErrServerUnreachable means no usable answer came back: the name did not resolve, the
	// connection or TLS failed, the call timed out, the server redirected, or the answer was
	// too large.
	ErrServerUnreachable = errors.New("ports: server not reachable")
	// ErrAddressRefused means the server's name resolves to an address that is not public
	// (core.CheckAddr). It wraps ErrServerUnreachable, so a caller that does not care about
	// the difference can test for that.
	ErrAddressRefused = errors.Join(ErrServerUnreachable, errors.New("ports: server address is not public"))
	// ErrReplyTooLarge means the server answered, but with more than MaxResponseBytes. It
	// wraps ErrServerUnreachable like ErrAddressRefused; a skill can tell the user that the
	// server is there but sent more than the bridge reads, instead of "not reachable".
	ErrReplyTooLarge = errors.Join(ErrServerUnreachable, errors.New("ports: server reply over the size limit"))
)

// ServerCall is one call to a user's server.
type ServerCall struct {
	// Method is GET or POST.
	Method string
	// Origin is the server.
	Origin core.Origin
	// Path is the path (core.ValidServerPath).
	Path string
	// Query is the query, or nil.
	Query url.Values
	// APIKeyHeader and APIKey, when APIKey is set, are sent as a header.
	APIKeyHeader string
	APIKey       string
	// Body is a JSON body for POST, or nil.
	Body []byte
	// MaxResponseBytes caps the answer; a larger answer is ErrReplyTooLarge.
	MaxResponseBytes int64
	// Timeout bounds the call.
	Timeout time.Duration
}

// ServerReply is the answer of a user's server: its status, headers and body. Every status is
// a reply; only the absence of a usable answer is an error.
type ServerReply struct {
	Status int
	// Header holds the reply's headers, the first value of each; read it with HeaderValue.
	Header map[string]string
	Body   []byte
}

// HeaderValue returns the value of a reply header, matching its name case-insensitively as
// HTTP does, or "" when the reply has no such header.
func (r ServerReply) HeaderValue(name string) string {
	if v, ok := r.Header[name]; ok {
		return v
	}
	for k, v := range r.Header {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// Upstream calls users' servers. An implementation dials only public addresses, checks them
// again at connect time, uses TLS 1.2 or newer against the system roots, never follows a
// redirect (a 3xx is ErrServerUnreachable), caps the answer and honours the timeout. It never
// logs the call, the key or the answer.
type Upstream interface {
	Call(ctx context.Context, call ServerCall) (ServerReply, error)
}
