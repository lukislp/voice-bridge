package core

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"sort"
)

// Bounds of an assistant client secret. The secret is entered in the assistant's developer
// console and held in the key source under a kid (ADR 0001, section 4).
const (
	minClientSecretLen = 16
	maxClientSecretLen = 512
)

// ClientSecrets holds every accepted client secret of the assistant at the token endpoint.
// Every kid verifies, so a new secret can be added before the console carries it and the old
// one removed afterwards. It is immutable and safe for concurrent use.
type ClientSecrets struct {
	kids    []string
	digests [][sha256.Size]byte
}

// NewClientSecrets builds the set. Every kid must be 1..16 ASCII letters, digits, '_' or '-';
// every secret 16..512 printable ASCII characters.
func NewClientSecrets(secrets map[string][]byte) (*ClientSecrets, error) {
	if len(secrets) == 0 {
		return nil, fmt.Errorf("%w: no client secrets", ErrKeyRing)
	}
	kids := make([]string, 0, len(secrets))
	for kid := range secrets {
		kids = append(kids, kid)
	}
	sort.Strings(kids)
	c := &ClientSecrets{kids: kids}
	for _, kid := range kids {
		if !isIdent(kid, maxKIDLen) {
			return nil, fmt.Errorf("%w: a client secret id is not 1..%d characters of letters, digits, '_' or '-'", ErrKeyRing, maxKIDLen)
		}
		s := secrets[kid]
		if len(s) < minClientSecretLen || !isPrintableASCII(string(s), maxClientSecretLen) {
			return nil, fmt.Errorf("%w: client secret %q is not %d..%d printable ASCII characters", ErrKeyRing, kid, minClientSecretLen, maxClientSecretLen)
		}
		c.digests = append(c.digests, sha256.Sum256(s))
	}
	return c, nil
}

// Verify reports whether presented is one of the secrets. It compares fixed-length digests
// in constant time and always compares against every kid, so neither the length of a secret
// nor the position of the match shows in the timing.
func (c *ClientSecrets) Verify(presented string) bool {
	if c == nil {
		return false
	}
	d := sha256.Sum256([]byte(presented))
	match := 0
	for i := range c.digests {
		match |= subtle.ConstantTimeCompare(d[:], c.digests[i][:])
	}
	return match == 1
}

// String describes the set without secrets.
func (c *ClientSecrets) String() string {
	if c == nil {
		return "core.ClientSecrets(nil)"
	}
	return fmt.Sprintf("core.ClientSecrets{kids=%v secrets=%s}", c.kids, redacted)
}

// GoString is String, for %#v.
func (c *ClientSecrets) GoString() string { return c.String() }

// Format prints String for every verb.
func (c *ClientSecrets) Format(f fmt.State, _ rune) { writeRedacted(f, c.String()) }

// LogValue returns the description for log/slog.
func (c *ClientSecrets) LogValue() slog.Value { return slog.StringValue(c.String()) }
