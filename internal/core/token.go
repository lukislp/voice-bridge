package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// The token format of ADR 0001, section 5:
//
//	vb1.<type>.<kid>.<b64(nonce(12) || ciphertext || tag(16))>
//
// AES-256-GCM under the link key (types s and c) or the token key (types a and r), with
// AAD = "voice-bridge.v1" 0x00 app_id 0x00 skill_id 0x00 type 0x00 kid. A token of one type,
// one kid or one instance therefore never opens as another.

// TokenType is the type letter of a token.
type TokenType string

// The four token types.
const (
	// TypeLinkState is the sealed state that travels through the user's server during linking.
	TypeLinkState TokenType = "s"
	// TypeCode is the authorization code handed to the assistant.
	TypeCode TokenType = "c"
	// TypeAccess is the access token the assistant sends with every skill request.
	TypeAccess TokenType = "a"
	// TypeRefresh is the refresh token the assistant redeems for new tokens.
	TypeRefresh TokenType = "r"
)

// Lifetimes of ADR 0001, section 5, with the owner's decision Q3 for refresh tokens.
const (
	LinkStateLifetime = 10 * time.Minute
	CodeLifetime      = 5 * time.Minute
	AccessLifetime    = time.Hour
	RefreshLifetime   = 365 * 24 * time.Hour
)

const (
	tokenVersion = "vb1"
	aadLabel     = "voice-bridge.v1"
	gcmNonceLen  = 12
	gcmTagLen    = 16
	linkNonceLen = 16
	// maxTokenChars bounds a token before it is parsed. The worst case of ADR 0001, section 5
	// is about 560 characters; the padded test tokens of section 19 are 1,024.
	maxTokenChars = 2048
	// maxAssistantState bounds the assistant's state parameter (ADR 0001, section 5).
	maxAssistantState = 1024
	maxAPIKeyLen      = 512
	maxUserIDLen      = 64
	maxTimeZoneLen    = 64
	maxAppIDLen       = 64
	maxSkillIDLen     = 256
	// MaxRedirectURIs bounds the assistant redirect URIs of a profile; the index of one is
	// sealed into link states and codes.
	MaxRedirectURIs = 16
	// HKDF info strings of the two link subkeys.
	hkdfSeal = "voice-bridge.v1 link seal"
	hkdfPKCE = "voice-bridge.v1 link pkce"
)

// Errors of token handling. None of them carries key material or token text.
var (
	// ErrTokenMalformed means the string is not a token of the expected type.
	ErrTokenMalformed = errors.New("core: malformed token")
	// ErrTokenUnknownKey means the token names a kid that is not in the ring.
	ErrTokenUnknownKey = errors.New("core: token key id unknown")
	// ErrTokenInvalid means authentication or the payload check failed: the token was not
	// sealed by this instance, for this type and kid, or was altered.
	ErrTokenInvalid = errors.New("core: token invalid")
	// ErrTokenExpired means the token is authentic but past its expiry.
	ErrTokenExpired = errors.New("core: token expired")
	// ErrNoRandomness means the random source failed.
	ErrNoRandomness = errors.New("core: no randomness for a token nonce")
	// ErrBadTokenContent means a value to be sealed breaks a rule (length, syntax).
	ErrBadTokenContent = errors.New("core: token content invalid")
)

// Instance names the bridge instance every token is bound to.
type Instance struct {
	// AppID is the profile's app id.
	AppID string
	// SkillID is the assistant's id of the one skill the instance serves.
	SkillID string
}

func (in Instance) valid() bool {
	return isIdent(in.AppID, maxAppIDLen) && isPrintableASCII(in.SkillID, maxSkillIDLen)
}

// Link is what a link to a user's server consists of: the server's API key for this link,
// the server's origin, the user's id on the server and the server's time zone. It prints
// without the API key and the origin with every fmt verb and in slog, and has no JSON form.
type Link struct {
	APIKey   string
	Origin   Origin
	UserID   string
	TimeZone string
}

func (l Link) String() string {
	return fmt.Sprintf("core.Link{key=%s origin=%s user=%s tz=%s}", redacted, redacted, redacted, l.TimeZone)
}

// GoString is String, for %#v.
func (l Link) GoString() string { return l.String() }

// Format prints String for every verb.
func (l Link) Format(f fmt.State, _ rune) { writeRedacted(f, l.String()) }

// MarshalJSON refuses: a Link leaves the bridge only sealed.
func (Link) MarshalJSON() ([]byte, error) {
	return nil, errors.New("core: a Link has no JSON form; seal it")
}

func (l Link) validate() error {
	if !isPrintableASCII(l.APIKey, maxAPIKeyLen) || l.Origin.IsZero() ||
		!isPrintableASCII(l.UserID, maxUserIDLen) || !ValidTimeZoneName(l.TimeZone) {
		return ErrBadTokenContent
	}
	return nil
}

// ValidTimeZoneName reports whether s is empty or has the syntax of an IANA zone name:
// 1..64 characters of letters, digits, '/', '_', '+' and '-', not starting with '/' or '.'.
// Whether the zone exists is decided where it is loaded.
func ValidTimeZoneName(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > maxTimeZoneLen || s[0] == '/' || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') &&
			c != '/' && c != '_' && c != '+' && c != '-' {
			return false
		}
	}
	return true
}

// LinkState is the content of a link state token (type s): the assistant's parameters that
// the callback needs, the origin the user typed, the digest of the browser binding cookie and a
// nonce from which the PKCE verifier toward the server is derived.
type LinkState struct {
	// AssistantState is the assistant's state parameter, echoed back to it.
	AssistantState string
	// RedirectIndex is the index of the assistant's redirect URI in the profile.
	RedirectIndex int
	// CodeChallenge is the assistant's S256 challenge.
	CodeChallenge string
	// Origin is the user's server.
	Origin Origin
	// BrowserBinding is SHA-256 of the binding cookie set on the browser that typed the address
	// (NewBrowserBinding). The callback accepts the state only from that browser.
	BrowserBinding [sha256.Size]byte
	// ExpiresAt is set by sealing.
	ExpiresAt time.Time

	nonce [linkNonceLen]byte
	kid   string
}

func (s LinkState) validate() error {
	if s.AssistantState == "" || len(s.AssistantState) > maxAssistantState || !isPrintableASCII(s.AssistantState, maxAssistantState) ||
		s.RedirectIndex < 0 || s.RedirectIndex >= MaxRedirectURIs || !ValidChallenge(s.CodeChallenge) || s.Origin.IsZero() ||
		s.BrowserBinding == [sha256.Size]byte{} {
		return ErrBadTokenContent
	}
	return nil
}

// Code is the content of an authorization code (type c).
type Code struct {
	Link          Link
	CodeChallenge string
	RedirectIndex int
	IssuedAt      time.Time
	ExpiresAt     time.Time
}

// Grant is the content of an access token (type a) or a refresh token (type r).
type Grant struct {
	Link      Link
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// linkKeys are the two HKDF subkeys of one link key.
type linkKeys struct {
	seal cipher.AEAD
	pkce []byte
}

// Sealer seals and opens the tokens of one instance. It holds the link ring, the token ring,
// or both: the skill function needs only the token ring. It is immutable and safe for
// concurrent use.
type Sealer struct {
	inst      Instance
	linkRing  *KeyRing
	tokenRing *KeyRing
	link      map[string]linkKeys
	token     map[string]cipher.AEAD
}

// NewSealer builds the sealer of an instance. link or token may be nil, not both.
func NewSealer(inst Instance, link, token *KeyRing) (*Sealer, error) {
	if !inst.valid() {
		return nil, fmt.Errorf("%w: instance app id or skill id invalid", ErrKeyRing)
	}
	if link == nil && token == nil {
		return nil, fmt.Errorf("%w: no ring", ErrKeyRing)
	}
	s := &Sealer{inst: inst, linkRing: link, tokenRing: token}
	if link != nil {
		if err := link.expect(PurposeLink); err != nil {
			return nil, err
		}
		s.link = make(map[string]linkKeys, len(link.keys))
		for kid, key := range link.keys {
			sealKey, err := hkdf.Key(sha256.New, key, nil, hkdfSeal, KeyLen)
			if err != nil {
				return nil, fmt.Errorf("%w: key derivation failed", ErrKeyRing)
			}
			pkceKey, err := hkdf.Key(sha256.New, key, nil, hkdfPKCE, KeyLen)
			if err != nil {
				return nil, fmt.Errorf("%w: key derivation failed", ErrKeyRing)
			}
			aead, err := newGCM(sealKey)
			if err != nil {
				return nil, err
			}
			s.link[kid] = linkKeys{seal: aead, pkce: pkceKey}
		}
	}
	if token != nil {
		if err := token.expect(PurposeToken); err != nil {
			return nil, err
		}
		s.token = make(map[string]cipher.AEAD, len(token.keys))
		for kid, key := range token.keys {
			aead, err := newGCM(key)
			if err != nil {
				return nil, err
			}
			s.token[kid] = aead
		}
	}
	return s, nil
}

// CanLink reports whether the sealer holds the link ring.
func (s *Sealer) CanLink() bool { return s != nil && s.linkRing != nil }

// CanGrant reports whether the sealer holds the token ring.
func (s *Sealer) CanGrant() bool { return s != nil && s.tokenRing != nil }

// String describes the sealer without key material.
func (s *Sealer) String() string {
	if s == nil {
		return "core.Sealer(nil)"
	}
	return fmt.Sprintf("core.Sealer{app=%s link=%v token=%v}", s.inst.AppID, s.linkRing, s.tokenRing)
}

// Format prints String for every verb.
func (s *Sealer) Format(f fmt.State, _ rune) { writeRedacted(f, s.String()) }

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: bad key", ErrKeyRing)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: bad key", ErrKeyRing)
	}
	return aead, nil
}

// aad builds the associated data of a token.
func (s *Sealer) aad(t TokenType, kid string) []byte {
	return []byte(aadLabel + "\x00" + s.inst.AppID + "\x00" + s.inst.SkillID + "\x00" + string(t) + "\x00" + kid)
}

// ringFor returns the ring of a token type and a lookup of its AEAD per kid.
func (s *Sealer) ringFor(t TokenType) (*KeyRing, func(kid string) (cipher.AEAD, bool), error) {
	switch t {
	case TypeLinkState, TypeCode:
		if s.linkRing == nil {
			return nil, nil, ErrWrongPurpose
		}
		return s.linkRing, func(kid string) (cipher.AEAD, bool) { k, ok := s.link[kid]; return k.seal, ok }, nil
	case TypeAccess, TypeRefresh:
		if s.tokenRing == nil {
			return nil, nil, ErrWrongPurpose
		}
		return s.tokenRing, func(kid string) (cipher.AEAD, bool) { a, ok := s.token[kid]; return a, ok }, nil
	}
	return nil, nil, ErrTokenMalformed
}

// seal encrypts a payload as a token of type t under the kid current at now.
func (s *Sealer) seal(t TokenType, payload any, now time.Time, rnd io.Reader) (string, string, error) {
	ring, aeadOf, err := s.ringFor(t)
	if err != nil {
		return "", "", err
	}
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return "", "", ErrBadTokenContent
	}
	kid := ring.CurrentKID(now)
	aead, ok := aeadOf(kid)
	if !ok {
		return "", "", fmt.Errorf("%w: no key for the current kid", ErrKeyRing)
	}
	nonce := make([]byte, gcmNonceLen)
	if _, err := io.ReadFull(rnd, nonce); err != nil {
		return "", "", ErrNoRandomness
	}
	sealed := aead.Seal(nonce, nonce, plaintext, s.aad(t, kid))
	tok := tokenVersion + "." + string(t) + "." + kid + "." + encodeB64(sealed)
	if len(tok) > maxTokenChars {
		return "", "", ErrBadTokenContent
	}
	return tok, kid, nil
}

// open authenticates and decrypts a token of type t and returns its plaintext and kid.
func (s *Sealer) open(t TokenType, tok string) ([]byte, string, error) {
	_, aeadOf, err := s.ringFor(t)
	if err != nil {
		return nil, "", err
	}
	if len(tok) > maxTokenChars {
		return nil, "", ErrTokenMalformed
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 4 || parts[0] != tokenVersion || parts[1] != string(t) || !isIdent(parts[2], maxKIDLen) {
		return nil, "", ErrTokenMalformed
	}
	blob, ok := decodeB64(parts[3], maxTokenChars)
	if !ok || len(blob) < gcmNonceLen+gcmTagLen {
		return nil, "", ErrTokenMalformed
	}
	kid := parts[2]
	aead, known := aeadOf(kid)
	if !known {
		return nil, "", ErrTokenUnknownKey
	}
	plaintext, err := aead.Open(nil, blob[:gcmNonceLen], blob[gcmNonceLen:], s.aad(t, kid))
	if err != nil {
		return nil, "", ErrTokenInvalid
	}
	return plaintext, kid, nil
}

// decodeExact decodes a JSON object that has exactly the given members, each once, into
// dst. Members a reader does not know are refused: only the bridge writes these payloads.
func decodeExact(data []byte, dst any, members ...string) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || len(raw) != len(members) {
		return ErrTokenInvalid
	}
	for _, m := range members {
		if _, ok := raw[m]; !ok {
			return ErrTokenInvalid
		}
	}
	if !decodeSingleObject(data, dst, true) {
		return ErrTokenInvalid
	}
	return nil
}

func expired(now time.Time, exp int64) bool { return now.Unix() >= exp }

type statePayload struct {
	AS  string `json:"as"`
	RI  int    `json:"ri"`
	CC  string `json:"cc"`
	O   string `json:"o"`
	BB  string `json:"bb"`
	N   string `json:"n"`
	EXP int64  `json:"exp"`
}

// SealLinkState seals st with a fresh nonce; ExpiresAt is set to now + LinkStateLifetime. It
// returns the token and the state as sealed, from which ServerVerifier derives the verifier.
func (s *Sealer) SealLinkState(st LinkState, now time.Time, rnd io.Reader) (string, LinkState, error) {
	if err := st.validate(); err != nil {
		return "", LinkState{}, err
	}
	if _, err := io.ReadFull(rnd, st.nonce[:]); err != nil {
		return "", LinkState{}, ErrNoRandomness
	}
	st.ExpiresAt = time.Unix(now.Add(LinkStateLifetime).Unix(), 0).UTC()
	p := statePayload{AS: st.AssistantState, RI: st.RedirectIndex, CC: st.CodeChallenge, O: st.Origin.String(),
		BB: encodeB64(st.BrowserBinding[:]), N: encodeB64(st.nonce[:]), EXP: st.ExpiresAt.Unix()}
	tok, kid, err := s.seal(TypeLinkState, p, now, rnd)
	if err != nil {
		return "", LinkState{}, err
	}
	st.kid = kid
	return tok, st, nil
}

// OpenLinkState opens a link state token. An authentic but expired state returns
// ErrTokenExpired and the zero LinkState.
func (s *Sealer) OpenLinkState(tok string, now time.Time) (LinkState, error) {
	plaintext, kid, err := s.open(TypeLinkState, tok)
	if err != nil {
		return LinkState{}, err
	}
	var p statePayload
	if err := decodeExact(plaintext, &p, "as", "ri", "cc", "o", "bb", "n", "exp"); err != nil {
		return LinkState{}, err
	}
	o, err := ParseOrigin(p.O)
	if err != nil {
		return LinkState{}, ErrTokenInvalid
	}
	n, ok := decodeB64(p.N, 64)
	if !ok || len(n) != linkNonceLen {
		return LinkState{}, ErrTokenInvalid
	}
	bb, ok := decodeB64(p.BB, 64)
	if !ok || len(bb) != sha256.Size {
		return LinkState{}, ErrTokenInvalid
	}
	st := LinkState{AssistantState: p.AS, RedirectIndex: p.RI, CodeChallenge: p.CC, Origin: o,
		ExpiresAt: time.Unix(p.EXP, 0).UTC(), kid: kid}
	copy(st.nonce[:], n)
	copy(st.BrowserBinding[:], bb)
	if err := st.validate(); err != nil {
		return LinkState{}, ErrTokenInvalid
	}
	if expired(now, p.EXP) {
		return LinkState{}, ErrTokenExpired
	}
	return st, nil
}

// ServerVerifier derives the PKCE verifier toward the user's server from a link state:
// b64(HMAC-SHA-256(K_pkce(kid), "pkce" 0x00 nonce)), 43 characters. It is never sent to the
// browser; the callback recomputes it from the opened state.
func (s *Sealer) ServerVerifier(st LinkState) (string, error) {
	if s.linkRing == nil {
		return "", ErrWrongPurpose
	}
	k, ok := s.link[st.kid]
	if !ok {
		return "", ErrTokenUnknownKey
	}
	h := hmac.New(sha256.New, k.pkce)
	h.Write([]byte("pkce\x00"))
	h.Write(st.nonce[:])
	return encodeB64(h.Sum(nil)), nil
}

type codePayload struct {
	K   string `json:"k"`
	O   string `json:"o"`
	U   string `json:"u"`
	TZ  string `json:"tz"`
	CC  string `json:"cc"`
	RI  int    `json:"ri"`
	IAT int64  `json:"iat"`
	EXP int64  `json:"exp"`
}

// SealCode seals an authorization code for link, bound to the assistant's challenge and
// redirect URI index, valid for CodeLifetime from now.
func (s *Sealer) SealCode(link Link, codeChallenge string, redirectIndex int, now time.Time, rnd io.Reader) (string, error) {
	if err := link.validate(); err != nil {
		return "", err
	}
	if !ValidChallenge(codeChallenge) || redirectIndex < 0 || redirectIndex >= MaxRedirectURIs {
		return "", ErrBadTokenContent
	}
	p := codePayload{K: link.APIKey, O: link.Origin.String(), U: link.UserID, TZ: link.TimeZone,
		CC: codeChallenge, RI: redirectIndex, IAT: now.Unix(), EXP: now.Add(CodeLifetime).Unix()}
	tok, _, err := s.seal(TypeCode, p, now, rnd)
	return tok, err
}

// OpenCode opens an authorization code.
func (s *Sealer) OpenCode(tok string, now time.Time) (Code, error) {
	plaintext, _, err := s.open(TypeCode, tok)
	if err != nil {
		return Code{}, err
	}
	var p codePayload
	if err := decodeExact(plaintext, &p, "k", "o", "u", "tz", "cc", "ri", "iat", "exp"); err != nil {
		return Code{}, err
	}
	link, err := linkFrom(p.K, p.O, p.U, p.TZ)
	if err != nil || !ValidChallenge(p.CC) || p.RI < 0 || p.RI >= MaxRedirectURIs || p.EXP <= p.IAT {
		return Code{}, ErrTokenInvalid
	}
	if expired(now, p.EXP) {
		return Code{}, ErrTokenExpired
	}
	return Code{Link: link, CodeChallenge: p.CC, RedirectIndex: p.RI,
		IssuedAt: time.Unix(p.IAT, 0).UTC(), ExpiresAt: time.Unix(p.EXP, 0).UTC()}, nil
}

type grantPayload struct {
	K   string `json:"k"`
	O   string `json:"o"`
	U   string `json:"u"`
	TZ  string `json:"tz"`
	IAT int64  `json:"iat"`
	EXP int64  `json:"exp"`
}

func linkFrom(k, o, u, tz string) (Link, error) {
	origin, err := ParseOrigin(o)
	if err != nil {
		return Link{}, ErrTokenInvalid
	}
	l := Link{APIKey: k, Origin: origin, UserID: u, TimeZone: tz}
	if err := l.validate(); err != nil {
		return Link{}, ErrTokenInvalid
	}
	return l, nil
}

// lifetimeOf returns the lifetime of an access or refresh token.
func lifetimeOf(t TokenType) (time.Duration, bool) {
	switch t {
	case TypeAccess:
		return AccessLifetime, true
	case TypeRefresh:
		return RefreshLifetime, true
	}
	return 0, false
}

// SealGrant seals an access token (TypeAccess) or a refresh token (TypeRefresh) for link,
// valid for its lifetime from now. A refresh token is sliding: every refresh seals a new one.
func (s *Sealer) SealGrant(t TokenType, link Link, now time.Time, rnd io.Reader) (string, error) {
	life, ok := lifetimeOf(t)
	if !ok {
		return "", ErrBadTokenContent
	}
	if err := link.validate(); err != nil {
		return "", err
	}
	p := grantPayload{K: link.APIKey, O: link.Origin.String(), U: link.UserID, TZ: link.TimeZone,
		IAT: now.Unix(), EXP: now.Add(life).Unix()}
	tok, _, err := s.seal(t, p, now, rnd)
	return tok, err
}

// OpenGrant opens an access token (TypeAccess) or a refresh token (TypeRefresh).
func (s *Sealer) OpenGrant(t TokenType, tok string, now time.Time) (Grant, error) {
	if _, ok := lifetimeOf(t); !ok {
		return Grant{}, ErrTokenMalformed
	}
	plaintext, _, err := s.open(t, tok)
	if err != nil {
		return Grant{}, err
	}
	var p grantPayload
	if err := decodeExact(plaintext, &p, "k", "o", "u", "tz", "iat", "exp"); err != nil {
		return Grant{}, err
	}
	link, err := linkFrom(p.K, p.O, p.U, p.TZ)
	if err != nil || p.EXP <= p.IAT {
		return Grant{}, ErrTokenInvalid
	}
	if expired(now, p.EXP) {
		return Grant{}, ErrTokenExpired
	}
	return Grant{Link: link, IssuedAt: time.Unix(p.IAT, 0).UTC(), ExpiresAt: time.Unix(p.EXP, 0).UTC()}, nil
}
