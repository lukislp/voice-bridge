package core

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var updateVectors = flag.Bool("update", false, "rewrite testdata/vectors.json")

func TestGrantRoundTrip(t *testing.T) {
	s := testSealer(t)
	link := testLink(t)
	for _, typ := range []TokenType{TypeAccess, TypeRefresh} {
		tok, err := s.SealGrant(typ, link, epoch, &counter{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tok, "vb1."+string(typ)+".t1.") {
			t.Errorf("token %q has the wrong prefix", tok)
		}
		g, err := s.OpenGrant(typ, tok, epoch)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if g.Link.APIKey != link.APIKey || g.Link.Origin != link.Origin || g.Link.UserID != link.UserID || g.Link.TimeZone != link.TimeZone {
			t.Errorf("%s: link changed", typ)
		}
		life, _ := lifetimeOf(typ)
		if !g.IssuedAt.Equal(epoch) || !g.ExpiresAt.Equal(epoch.Add(life)) {
			t.Errorf("%s: times %v %v", typ, g.IssuedAt, g.ExpiresAt)
		}
	}
}

func TestTokenLifetimes(t *testing.T) {
	if AccessLifetime != time.Hour || RefreshLifetime != 365*24*time.Hour || CodeLifetime != 5*time.Minute || LinkStateLifetime != 10*time.Minute {
		t.Fatal("lifetimes differ from ADR 0001, section 5")
	}
}

func TestTokenExpiry(t *testing.T) {
	s := testSealer(t)
	link := testLink(t)
	tests := []struct {
		name  string
		seal  func() (string, error)
		open  func(tok string, now time.Time) error
		life  time.Duration
		ttype TokenType
	}{
		{"access", func() (string, error) { return s.SealGrant(TypeAccess, link, epoch, &counter{}) },
			func(tok string, now time.Time) error { _, err := s.OpenGrant(TypeAccess, tok, now); return err }, AccessLifetime, TypeAccess},
		{"refresh", func() (string, error) { return s.SealGrant(TypeRefresh, link, epoch, &counter{}) },
			func(tok string, now time.Time) error { _, err := s.OpenGrant(TypeRefresh, tok, now); return err }, RefreshLifetime, TypeRefresh},
		{"code", func() (string, error) { return s.SealCode(link, testChallenge, 0, epoch, &counter{}) },
			func(tok string, now time.Time) error { _, err := s.OpenCode(tok, now); return err }, CodeLifetime, TypeCode},
		{"state", func() (string, error) {
			tok, _, err := s.SealLinkState(LinkState{AssistantState: "abc", CodeChallenge: testChallenge, Origin: link.Origin, BrowserBinding: testBinding}, epoch, &counter{})
			return tok, err
		}, func(tok string, now time.Time) error { _, err := s.OpenLinkState(tok, now); return err }, LinkStateLifetime, TypeLinkState},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok, err := tt.seal()
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.open(tok, epoch.Add(tt.life-time.Second)); err != nil {
				t.Errorf("one second before expiry: %v", err)
			}
			if err := tt.open(tok, epoch.Add(tt.life)); !errors.Is(err, ErrTokenExpired) {
				t.Errorf("at expiry: %v, want ErrTokenExpired", err)
			}
		})
	}
}

// tamper flips one bit of the sealed part of a token at byte offset i.
func tamper(t *testing.T, tok string, i int) string {
	t.Helper()
	parts := strings.Split(tok, ".")
	blob, ok := decodeB64(parts[3], maxTokenChars)
	if !ok {
		t.Fatal("token does not decode")
	}
	blob[i%len(blob)] ^= 0x01
	parts[3] = encodeB64(blob)
	return strings.Join(parts, ".")
}

func TestTokenTamperIsInvalid(t *testing.T) {
	s := testSealer(t)
	tok, err := s.SealGrant(TypeAccess, testLink(t), epoch, &counter{})
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := decodeB64(strings.Split(tok, ".")[3], maxTokenChars)
	for i := 0; i < len(blob); i++ { // nonce, ciphertext and tag, every byte
		if _, err := s.OpenGrant(TypeAccess, tamper(t, tok, i), epoch); !errors.Is(err, ErrTokenInvalid) {
			t.Fatalf("byte %d flipped: %v, want ErrTokenInvalid", i, err)
		}
	}
}

func TestTokenWrongKID(t *testing.T) {
	s := testSealer(t)
	tok, _ := s.SealGrant(TypeAccess, testLink(t), epoch, &counter{})
	tests := []struct {
		name string
		tok  string
		want error
	}{
		{"unknown kid", strings.Replace(tok, ".t1.", ".t9.", 1), ErrTokenUnknownKey},
		{"kid of the link ring", strings.Replace(tok, ".t1.", ".l1.", 1), ErrTokenUnknownKey},
		{"malformed kid", strings.Replace(tok, ".t1.", ".t!1.", 1), ErrTokenMalformed},
		{"empty kid", strings.Replace(tok, ".t1.", "..", 1), ErrTokenMalformed},
	}
	for _, tt := range tests {
		if _, err := s.OpenGrant(TypeAccess, tt.tok, epoch); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	// A second token ring that has a kid of the same name but another key: the AAD and the
	// key differ, so the token does not open.
	other := sealerFor(t, testInstance, nil, map[string][]byte{"t1": key(9)})
	if _, err := other.OpenGrant(TypeAccess, tok, epoch); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("other key under the same kid: %v", err)
	}
}

func TestTokenRelabelledKIDDoesNotOpen(t *testing.T) {
	// Both kids hold the same key bytes: only the AAD binds the kid, and it must.
	s := sealerFor(t, testInstance, nil, map[string][]byte{"t1": key(2), "t2": key(2)})
	tok, _ := s.SealGrant(TypeAccess, testLink(t), epoch, &counter{})
	kid := strings.Split(tok, ".")[2]
	other := "t1"
	if kid == "t1" {
		other = "t2"
	}
	if _, err := s.OpenGrant(TypeAccess, strings.Replace(tok, "."+kid+".", "."+other+".", 1), epoch); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("relabelled kid: %v, want ErrTokenInvalid", err)
	}
}

func TestTokenWrongAAD(t *testing.T) {
	link := testLink(t)
	s := testSealer(t)
	access, _ := s.SealGrant(TypeAccess, link, epoch, &counter{})
	refresh, _ := s.SealGrant(TypeRefresh, link, epoch, &counter{})
	code, _ := s.SealCode(link, testChallenge, 0, epoch, &counter{})

	// Another app or another skill with the very same keys.
	otherApp := sealerFor(t, Instance{AppID: "otherapp", SkillID: testInstance.SkillID}, map[string][]byte{"l1": key(1)}, map[string][]byte{"t1": key(2)})
	otherSkill := sealerFor(t, Instance{AppID: testInstance.AppID, SkillID: "amzn1.ask.skill.other"}, map[string][]byte{"l1": key(1)}, map[string][]byte{"t1": key(2)})
	for name, o := range map[string]*Sealer{"other app": otherApp, "other skill": otherSkill} {
		if _, err := o.OpenGrant(TypeAccess, access, epoch); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%s: %v, want ErrTokenInvalid", name, err)
		}
		if _, err := o.OpenCode(code, epoch); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%s code: %v, want ErrTokenInvalid", name, err)
		}
	}
	// Another type: the type letter is checked first, and a relabelled type fails the AAD.
	if _, err := s.OpenGrant(TypeRefresh, access, epoch); !errors.Is(err, ErrTokenMalformed) {
		t.Errorf("access as refresh: %v", err)
	}
	relabelled := strings.Replace(refresh, "vb1.r.", "vb1.a.", 1)
	if _, err := s.OpenGrant(TypeAccess, relabelled, epoch); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("refresh relabelled as access: %v, want ErrTokenInvalid", err)
	}
	if _, err := s.OpenCode(strings.Replace(access, "vb1.a.", "vb1.c.", 1), epoch); err == nil {
		t.Error("an access token opened as a code")
	}
}

func TestTokenMalformed(t *testing.T) {
	s := testSealer(t)
	for _, tok := range []string{
		"", "vb1", "vb1.a.t1", "vb2.a.t1.AAAA", "vb1.a.t1.AAAA", "vb1.a.t1.!!!!", "vb1.a.t1.AAAA.extra",
		"vb1.a.t1." + strings.Repeat("A", maxTokenChars),
	} {
		if _, err := s.OpenGrant(TypeAccess, tok, epoch); !errors.Is(err, ErrTokenMalformed) {
			t.Errorf("%q: %v, want ErrTokenMalformed", tok, err)
		}
	}
	if _, err := s.OpenGrant(TypeCode, "vb1.c.l1.AAAA", epoch); !errors.Is(err, ErrTokenMalformed) {
		t.Errorf("OpenGrant with a code type: %v", err)
	}
}

// sealRaw seals an arbitrary payload the way the sealer does, to test the payload checks.
func sealRaw(t *testing.T, s *Sealer, typ TokenType, kid string, payload string) string {
	t.Helper()
	var k []byte
	switch typ {
	case TypeAccess, TypeRefresh:
		k = s.tokenRing.keys[kid]
		block, _ := aes.NewCipher(k)
		aead, _ := cipher.NewGCM(block)
		nonce := make([]byte, 12)
		return "vb1." + string(typ) + "." + kid + "." + encodeB64(aead.Seal(nonce, nonce, []byte(payload), s.aad(typ, kid)))
	default:
		aead := s.link[kid].seal
		nonce := make([]byte, 12)
		return "vb1." + string(typ) + "." + kid + "." + encodeB64(aead.Seal(nonce, nonce, []byte(payload), s.aad(typ, kid)))
	}
}

func TestTokenPayloadIsStrict(t *testing.T) {
	s := testSealer(t)
	exp := epoch.Add(time.Hour).Unix()
	good := fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","tz":"","iat":%d,"exp":%d}`, epoch.Unix(), exp)
	if _, err := s.OpenGrant(TypeAccess, sealRaw(t, s, TypeAccess, "t1", good), epoch); err != nil {
		t.Fatalf("good payload: %v", err)
	}
	bad := map[string]string{
		"unknown member":       fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","tz":"","iat":%d,"exp":%d,"x":1}`, epoch.Unix(), exp),
		"missing member":       fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"trailing data":        good + "{}",
		"not an object":        `[]`,
		"wrong type":           fmt.Sprintf(`{"k":1,"o":"https://a.example.org","u":"1","tz":"","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"origin not canonical": fmt.Sprintf(`{"k":"key","o":"https://A.example.org/","u":"1","tz":"","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"origin ip":            fmt.Sprintf(`{"k":"key","o":"https://127.0.0.1","u":"1","tz":"","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"key with space":       fmt.Sprintf(`{"k":"a b","o":"https://a.example.org","u":"1","tz":"","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"bad zone":             fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","tz":"../etc","iat":%d,"exp":%d}`, epoch.Unix(), exp),
		"exp before iat":       fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","tz":"","iat":%d,"exp":%d}`, exp, epoch.Unix()),
	}
	for name, p := range bad {
		if _, err := s.OpenGrant(TypeAccess, sealRaw(t, s, TypeAccess, "t1", p), epoch); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%s: %v, want ErrTokenInvalid", name, err)
		}
	}
	bbB64 := encodeB64(testBinding[:])
	badState := map[string]string{
		"short binding": fmt.Sprintf(`{"as":"x","ri":0,"cc":"%s","o":"https://a.example.org","bb":"AAAA","n":"AAAAAAAAAAAAAAAAAAAAAA","exp":%d}`, testChallenge, exp),
		"no binding":    fmt.Sprintf(`{"as":"x","ri":0,"cc":"%s","o":"https://a.example.org","n":"AAAAAAAAAAAAAAAAAAAAAA","exp":%d}`, testChallenge, exp),
		"short nonce":   fmt.Sprintf(`{"as":"x","ri":0,"cc":"%s","o":"https://a.example.org","bb":"%s","n":"AAAA","exp":%d}`, testChallenge, bbB64, exp),
		"bad index":     fmt.Sprintf(`{"as":"x","ri":99,"cc":"%s","o":"https://a.example.org","bb":"%s","n":"AAAAAAAAAAAAAAAAAAAAAA","exp":%d}`, testChallenge, bbB64, exp),
		"bad origin":    fmt.Sprintf(`{"as":"x","ri":0,"cc":"%s","o":"http://a.example.org","bb":"%s","n":"AAAAAAAAAAAAAAAAAAAAAA","exp":%d}`, testChallenge, bbB64, exp),
	}
	for name, p := range badState {
		if _, err := s.OpenLinkState(sealRaw(t, s, TypeLinkState, "l1", p), epoch); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("state %s: %v, want ErrTokenInvalid", name, err)
		}
	}
	badCode := fmt.Sprintf(`{"k":"key","o":"https://a.example.org","u":"1","tz":"","cc":"short","ri":0,"iat":%d,"exp":%d}`, epoch.Unix(), exp)
	if _, err := s.OpenCode(sealRaw(t, s, TypeCode, "l1", badCode), epoch); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("code with a bad challenge: %v", err)
	}
}

func TestSealRefusesBadContent(t *testing.T) {
	s := testSealer(t)
	good := testLink(t)
	bad := []Link{
		{APIKey: "", Origin: good.Origin, UserID: "1"},
		{APIKey: "a\r\nb", Origin: good.Origin, UserID: "1"},
		{APIKey: strings.Repeat("k", maxAPIKeyLen+1), Origin: good.Origin, UserID: "1"},
		{APIKey: "k", UserID: "1"},
		{APIKey: "k", Origin: good.Origin, UserID: ""},
		{APIKey: "k", Origin: good.Origin, UserID: "1", TimeZone: "/etc/passwd"},
	}
	for i, l := range bad {
		if _, err := s.SealGrant(TypeAccess, l, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
			t.Errorf("link %d: %v", i, err)
		}
		if _, err := s.SealCode(l, testChallenge, 0, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
			t.Errorf("code link %d: %v", i, err)
		}
	}
	if _, err := s.SealGrant(TypeCode, good, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
		t.Errorf("SealGrant of a code: %v", err)
	}
	if _, err := s.SealCode(good, "short", 0, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
		t.Errorf("bad challenge: %v", err)
	}
	if _, err := s.SealCode(good, testChallenge, MaxRedirectURIs, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
		t.Errorf("bad index: %v", err)
	}
	for _, st := range []LinkState{
		{AssistantState: "", CodeChallenge: testChallenge, Origin: good.Origin},
		{AssistantState: strings.Repeat("s", maxAssistantState+1), CodeChallenge: testChallenge, Origin: good.Origin},
		{AssistantState: "a b", CodeChallenge: testChallenge, Origin: good.Origin},
		{AssistantState: "s", CodeChallenge: "x", Origin: good.Origin},
		{AssistantState: "s", CodeChallenge: testChallenge},
		{AssistantState: "s", CodeChallenge: testChallenge, Origin: good.Origin, RedirectIndex: -1, BrowserBinding: testBinding},
		{AssistantState: "s", CodeChallenge: testChallenge, Origin: good.Origin},
	} {
		if _, _, err := s.SealLinkState(st, epoch, &counter{}); !errors.Is(err, ErrBadTokenContent) {
			t.Errorf("state %+v: %v", st.AssistantState, err)
		}
	}
	if _, err := s.SealGrant(TypeAccess, good, epoch, failingReader{}); !errors.Is(err, ErrNoRandomness) {
		t.Errorf("failing randomness: %v", err)
	}
	if _, _, err := s.SealLinkState(LinkState{AssistantState: "s", CodeChallenge: testChallenge, Origin: good.Origin, BrowserBinding: testBinding}, epoch, failingReader{}); !errors.Is(err, ErrNoRandomness) {
		t.Errorf("failing randomness for the state: %v", err)
	}
}

func TestSealerRings(t *testing.T) {
	tokenOnly := sealerFor(t, testInstance, nil, map[string][]byte{"t1": key(2)})
	if tokenOnly.CanLink() || !tokenOnly.CanGrant() {
		t.Fatal("token-only sealer capabilities")
	}
	if _, err := tokenOnly.SealCode(testLink(t), testChallenge, 0, epoch, &counter{}); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("code without the link ring: %v", err)
	}
	if _, err := tokenOnly.OpenLinkState("vb1.s.l1.AAAA", epoch); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("state without the link ring: %v", err)
	}
	if _, err := tokenOnly.ServerVerifier(LinkState{}); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("verifier without the link ring: %v", err)
	}
	linkOnly := sealerFor(t, testInstance, map[string][]byte{"l1": key(1)}, nil)
	if _, err := linkOnly.SealGrant(TypeAccess, testLink(t), epoch, &counter{}); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("grant without the token ring: %v", err)
	}
	if _, err := NewSealer(testInstance, nil, nil); err == nil {
		t.Error("a sealer without rings")
	}
	if _, err := NewSealer(Instance{AppID: "", SkillID: "x"}, nil, mustRing(t, PurposeToken, map[string][]byte{"t1": key(1)})); err == nil {
		t.Error("an instance without app id")
	}
	// Rings swapped: purposes are checked.
	if _, err := NewSealer(testInstance, mustRing(t, PurposeToken, map[string][]byte{"t1": key(1)}), nil); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("token ring as link ring: %v", err)
	}
	if _, err := NewSealer(testInstance, nil, mustRing(t, PurposeLink, map[string][]byte{"l1": key(1)})); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("link ring as token ring: %v", err)
	}
	var nilSealer *Sealer
	if nilSealer.CanLink() || nilSealer.CanGrant() || nilSealer.String() != "core.Sealer(nil)" {
		t.Error("nil sealer")
	}
	if got := fmt.Sprintf("%v %+v %#v %s", testSealer(t), testSealer(t), testSealer(t), testSealer(t)); strings.Contains(got, string(key(1))) {
		t.Error("a sealer prints key bytes")
	}
}

func TestSealUsesTheCurrentKID(t *testing.T) {
	s := sealerFor(t, testInstance, nil, map[string][]byte{"2026120112-1": key(1), "2026120113-1": key(2)})
	before, _ := s.SealGrant(TypeRefresh, testLink(t), epoch, &counter{})
	after, _ := s.SealGrant(TypeAccess, testLink(t), epoch.Add(time.Hour), &counter{})
	if !strings.Contains(before, ".2026120112-1.") || !strings.Contains(after, ".2026120113-1.") {
		t.Errorf("kids: %s / %s", before, after)
	}
	// A token of the old kid still opens after the new kid activates.
	if _, err := s.OpenGrant(TypeRefresh, before, epoch.Add(time.Hour)); err != nil {
		t.Errorf("old kid: %v", err)
	}
}

// TestLongestAssistantStateRoundTrips seals the longest assistant state the bridge accepts (Alexa
// sends about 1,100 characters) and checks that the token fits the parser's limit and opens again.
func TestLongestAssistantStateRoundTrips(t *testing.T) {
	s := testSealer(t)
	long := strings.Repeat("AbC+/9", maxAssistantState/6) + strings.Repeat("=", maxAssistantState%6)
	in := LinkState{AssistantState: long, RedirectIndex: 1, CodeChallenge: testChallenge,
		Origin: mustOrigin(t, "https://srv.example.org"), BrowserBinding: testBinding}
	tok, _, err := s.SealLinkState(in, epoch, &counter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) > maxTokenChars {
		t.Fatalf("sealed state is %d characters, the parser accepts %d", len(tok), maxTokenChars)
	}
	got, err := s.OpenLinkState(tok, epoch)
	if err != nil {
		t.Fatal(err)
	}
	if got.AssistantState != long {
		t.Error("the assistant state changed")
	}
}

func TestLinkStateAndServerVerifier(t *testing.T) {
	s := testSealer(t)
	in := LinkState{AssistantState: "alexa-state", RedirectIndex: 2, CodeChallenge: testChallenge, Origin: mustOrigin(t, "https://srv.example.org"), BrowserBinding: testBinding}
	tok, sealed, err := s.SealLinkState(in, epoch, &counter{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.OpenLinkState(tok, epoch)
	if err != nil {
		t.Fatal(err)
	}
	if got.AssistantState != in.AssistantState || got.RedirectIndex != 2 || got.CodeChallenge != testChallenge || got.Origin != in.Origin {
		t.Errorf("state changed: %+v", got)
	}
	v1, err := s.ServerVerifier(sealed)
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := s.ServerVerifier(got)
	if v1 != v2 || len(v1) != 43 || !ValidVerifier(v1) {
		t.Errorf("verifier %q / %q", v1, v2)
	}
	if strings.Contains(tok, v1) {
		t.Error("the verifier appears in the state")
	}
	// Another nonce, another verifier.
	_, sealed2, _ := s.SealLinkState(in, epoch, &counter{n: 100})
	if v3, _ := s.ServerVerifier(sealed2); v3 == v1 {
		t.Error("two states share a verifier")
	}
	// A state of an unknown kid has no verifier.
	if _, err := s.ServerVerifier(LinkState{kid: "zz"}); !errors.Is(err, ErrTokenUnknownKey) {
		t.Errorf("unknown kid: %v", err)
	}
}

func TestLinkSubkeysDiffer(t *testing.T) {
	// The seal key and the PKCE key of a link kid are distinct and neither is the raw key.
	s := testSealer(t)
	k := s.link["l1"]
	if string(k.pkce) == string(key(1)) {
		t.Error("the PKCE subkey is the raw key")
	}
	block, _ := aes.NewCipher(key(1))
	raw, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	sealed := raw.Seal(nil, nonce, []byte("x"), nil)
	if _, err := k.seal.Open(nil, nonce, sealed, nil); err == nil {
		t.Error("the seal subkey is the raw key")
	}
}

func TestLinkPrintsNoSecrets(t *testing.T) {
	l := testLink(t)
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		out := fmt.Sprintf(format, l)
		if strings.Contains(out, l.APIKey) || strings.Contains(out, "study.example.org") || strings.Contains(out, "42") {
			t.Errorf("%s prints a secret: %s", format, out)
		}
	}
	if _, err := json.Marshal(l); err == nil {
		t.Error("a Link has a JSON form")
	}
	if l.GoString() != l.String() {
		t.Error("GoString")
	}
}

func TestValidTimeZoneName(t *testing.T) {
	for s, want := range map[string]bool{
		"": true, "Europe/Berlin": true, "America/Argentina/Buenos_Aires": true, "Etc/GMT+1": true, "UTC": true,
		"/etc/passwd": false, "../x": false, "Europe/../x": false, "Europe Berlin": false, strings.Repeat("a", 65): false,
	} {
		if got := ValidTimeZoneName(s); got != want {
			t.Errorf("ValidTimeZoneName(%q) = %v", s, got)
		}
	}
}

// vectorFile is the form of testdata/vectors.json: tokens sealed with fixed keys, a fixed
// clock and the counter as randomness. A change of the format changes them; that must be a
// deliberate change with a new token version (ADR 0001, Consequences).
type vectorFile struct {
	Instance Instance          `json:"instance"`
	LinkKey  string            `json:"link_key_b64"`
	TokenKey string            `json:"token_key_b64"`
	Now      int64             `json:"now"`
	Tokens   map[string]string `json:"tokens"`
	Verifier string            `json:"server_verifier"`
}

func TestVectors(t *testing.T) {
	s := sealerFor(t, testInstance, map[string][]byte{"20261201-1": key(1)}, map[string][]byte{"20261201-1": key(2)})
	link := testLink(t)
	rnd := &counter{}
	state, st, err := s.SealLinkState(LinkState{AssistantState: "alexa-state", RedirectIndex: 1, CodeChallenge: testChallenge, Origin: link.Origin, BrowserBinding: testBinding}, epoch, rnd)
	if err != nil {
		t.Fatal(err)
	}
	verifier, _ := s.ServerVerifier(st)
	code, _ := s.SealCode(link, testChallenge, 1, epoch, rnd)
	access, _ := s.SealGrant(TypeAccess, link, epoch, rnd)
	refresh, _ := s.SealGrant(TypeRefresh, link, epoch, rnd)
	got := vectorFile{Instance: testInstance, LinkKey: encodeB64(key(1)), TokenKey: encodeB64(key(2)), Now: epoch.Unix(),
		Tokens: map[string]string{"s": state, "c": code, "a": access, "r": refresh}, Verifier: verifier}
	path := filepath.Join("testdata", "vectors.json")
	if *updateVectors {
		data, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path) //nolint:gosec // a fixed test data path
	if err != nil {
		t.Fatal(err)
	}
	var want vectorFile
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(want) != fmt.Sprint(got) {
		t.Errorf("vectors changed:\n got %+v\nwant %+v", got, want)
	}
	// Each vector opens with the expected content.
	if _, err := s.OpenLinkState(want.Tokens["s"], epoch); err != nil {
		t.Errorf("state vector: %v", err)
	}
	if c, err := s.OpenCode(want.Tokens["c"], epoch); err != nil || c.Link.APIKey != link.APIKey || c.RedirectIndex != 1 {
		t.Errorf("code vector: %v", err)
	}
	for _, typ := range []TokenType{TypeAccess, TypeRefresh} {
		if g, err := s.OpenGrant(typ, want.Tokens[string(typ)], epoch); err != nil || g.Link.UserID != "42" {
			t.Errorf("%s vector: %v", typ, err)
		}
	}
	// The length estimate of ADR 0001, section 5: about 330 characters for an access token
	// with a short origin; never above the cap.
	if n := len(want.Tokens["a"]); n < 200 || n > 400 {
		t.Errorf("access token length %d far from the estimate", n)
	}
}

func TestWorstCaseTokenLength(t *testing.T) {
	s := testSealer(t)
	host := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + ".example.org"
	l := Link{APIKey: strings.Repeat("k", 64), Origin: mustOrigin(t, "https://"+host), UserID: "1234567890", TimeZone: "America/Argentina/Buenos_Aires"}
	tok, err := s.SealGrant(TypeRefresh, l, epoch, &counter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) > 700 {
		t.Errorf("worst case token is %d characters", len(tok))
	}
}
