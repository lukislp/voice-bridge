package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPKCE(t *testing.T) {
	// RFC 7636, appendix B.
	if got := S256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("S256 = %s", got)
	}
	tests := []struct {
		name               string
		verifier, challeng string
		want               bool
	}{
		{"rfc vector", testVerifier, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", true},
		{"other verifier", strings.Repeat("a", 43), "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", false},
		{"verifier too short", strings.Repeat("a", 42), S256(strings.Repeat("a", 42)), false},
		{"verifier too long", strings.Repeat("a", 129), S256(strings.Repeat("a", 129)), false},
		{"verifier max", strings.Repeat("a", 128), S256(strings.Repeat("a", 128)), true},
		{"verifier bad char", strings.Repeat("a", 42) + "+", S256(strings.Repeat("a", 42) + "+"), false},
		{"verifier unreserved", strings.Repeat("-._~", 11), S256(strings.Repeat("-._~", 11)), true},
		{"challenge padded", testVerifier, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM=", false},
		{"challenge plain", testVerifier, testVerifier, false},
		{"challenge empty", testVerifier, "", false},
		{"challenge std alphabet", testVerifier, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw+cM", false},
	}
	for _, tt := range tests {
		if got := VerifyS256(tt.verifier, tt.challeng); got != tt.want {
			t.Errorf("%s: VerifyS256 = %v", tt.name, got)
		}
	}
	if ValidChallenge(strings.Repeat("_", 43)) {
		t.Error("a challenge with non-zero trailing bits was accepted")
	}
}

func TestNormalizeChallenge(t *testing.T) {
	const canonical = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	tests := []struct {
		name, in, want string
		ok             bool
	}{
		{"canonical", canonical, canonical, true},
		{"one padding character", canonical + "=", canonical, true},
		{"standard alphabet", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw+cM", canonical, true},
		{"standard alphabet and padding", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw+cM=", canonical, true},
		{"two padding characters", canonical + "==", "", false},
		{"too short", "abc", "", false},
		{"not base64", strings.Repeat("!", 43), "", false},
		{"empty", "", "", false},
	}
	for _, tt := range tests {
		got, ok := NormalizeChallenge(tt.in)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("%s: NormalizeChallenge = %q, %v; want %q, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
	// The normalized form verifies exactly like the canonical one.
	if n, ok := NormalizeChallenge(canonical + "="); !ok || !VerifyS256(testVerifier, n) {
		t.Error("a normalized challenge does not verify")
	}
}

func TestValidAssistantState(t *testing.T) {
	tests := map[string]bool{
		"":                                       false,
		"abc":                                    true,
		"a b":                                    true,
		"a\x01b":                                 false,
		"grün":                                   false,
		strings.Repeat("s", maxAssistantState):   true,
		strings.Repeat("s", maxAssistantState+1): false,
	}
	for in, want := range tests {
		if got := ValidAssistantState(in); got != want {
			t.Errorf("ValidAssistantState(%.20q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseKIDAndSelect(t *testing.T) {
	tests := []struct {
		kid     string
		want    time.Time
		wantErr bool
	}{
		{"k1", time.Time{}, false},
		{"20261201-1", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), false},
		{"2026120113-1", time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC), false},
		{"20261340-1", time.Time{}, true},
		{"2026113024-1", time.Time{}, true},
		{"202612011-1", time.Time{}, false}, // 9 digits: no date form
		{"20261201", time.Time{}, false},
	}
	for _, tt := range tests {
		got, err := ParseKID(tt.kid)
		if (err != nil) != tt.wantErr || !got.Equal(tt.want) {
			t.Errorf("ParseKID(%q) = %v, %v", tt.kid, got, err)
		}
	}
	at := map[string]time.Time{"20261201-1": epoch.Add(-time.Hour), "2026120113-1": epoch.Add(time.Hour)}
	if kid, _ := SelectKID(at, epoch); kid != "20261201-1" {
		t.Errorf("before activation: %s", kid)
	}
	if kid, _ := SelectKID(at, epoch.Add(time.Hour)); kid != "2026120113-1" {
		t.Errorf("after activation: %s", kid)
	}
	if kid, _ := SelectKID(map[string]time.Time{"b": epoch.Add(time.Hour), "a": epoch.Add(2 * time.Hour)}, epoch); kid != "a" {
		t.Errorf("none active: %s, want the lowest", kid)
	}
	if _, ok := SelectKID(nil, epoch); ok {
		t.Error("an empty map has a kid")
	}
}

func TestNewKeyRing(t *testing.T) {
	bad := []struct {
		name    string
		purpose Purpose
		keys    map[string][]byte
	}{
		{"unknown purpose", "other", map[string][]byte{"k1": key(1)}},
		{"no keys", PurposeToken, nil},
		{"short key", PurposeToken, map[string][]byte{"k1": key(1)[:31]}},
		{"long key", PurposeToken, map[string][]byte{"k1": append(key(1), 0)}},
		{"bad kid", PurposeToken, map[string][]byte{"k.1": key(1)}},
		{"long kid", PurposeToken, map[string][]byte{strings.Repeat("k", 17): key(1)}},
		{"bad date kid", PurposeToken, map[string][]byte{"20261340-1": key(1)}},
	}
	for _, tt := range bad {
		if _, err := NewKeyRing(tt.purpose, tt.keys); !errors.Is(err, ErrKeyRing) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	src := key(7)
	r := mustRing(t, PurposeLink, map[string][]byte{"b": src, "a": key(8)})
	src[0] = 0 // the ring copied the bytes
	if r.keys["b"][0] != 7 || r.Purpose() != PurposeLink || fmt.Sprint(r.KIDs()) != "[a b]" {
		t.Error("ring content")
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(format, r); strings.Contains(out, string(key(8))) || !strings.Contains(out, redacted) {
			t.Errorf("%s: %s", format, out)
		}
	}
	if r.GoString() != r.String() {
		t.Error("GoString")
	}
	var nilRing *KeyRing
	if nilRing.String() != "core.KeyRing(nil)" || nilRing.expect(PurposeLink) == nil {
		t.Error("nil ring")
	}
}

func TestClientSecrets(t *testing.T) {
	c, err := NewClientSecrets(map[string][]byte{"s1": []byte("first-secret-0123456"), "s2": []byte("second-secret-012345")})
	if err != nil {
		t.Fatal(err)
	}
	for presented, want := range map[string]bool{
		"first-secret-0123456": true, "second-secret-012345": true, "first-secret-012345": false, "": false,
		"first-secret-01234567": false,
	} {
		if got := c.Verify(presented); got != want {
			t.Errorf("Verify(%q) = %v", presented, got)
		}
	}
	for name, m := range map[string]map[string][]byte{
		"none":      nil,
		"short":     {"s1": []byte("short")},
		"space":     {"s1": []byte("has a space in it!!")},
		"bad kid":   {"s.1": []byte("first-secret-0123456")},
		"too long":  {"s1": []byte(strings.Repeat("x", 513))},
		"non-ascii": {"s1": []byte("geheimes-passwört-123")},
	} {
		if _, err := NewClientSecrets(m); !errors.Is(err, ErrKeyRing) {
			t.Errorf("%s: %v", name, err)
		}
	}
	out := fmt.Sprintf("%v %+v %#v %s", c, c, c, c)
	if strings.Contains(out, "first-secret") || c.GoString() != c.String() {
		t.Errorf("secrets printed: %s", out)
	}
	var nilSecrets *ClientSecrets
	if nilSecrets.Verify("x") || nilSecrets.String() != "core.ClientSecrets(nil)" {
		t.Error("nil secrets")
	}
}

func TestLocale(t *testing.T) {
	supported := []string{"de-DE", "en-US", "en-GB"}
	tests := map[string]string{
		"de-DE": "de-DE", "de-AT": "de-DE", "de": "de-DE", "en-GB": "en-GB", "en-gb": "en-GB",
		"en-US": "en-US", "en-AU": "en-US", "en-IN": "en-US", "fr-FR": "en-US", "": "en-US", "xx_YY": "en-US",
		"es-419": "en-US", "d": "en-US",
	}
	for in, want := range tests {
		if got := ResolveLocale(in, supported, "en-US"); got != want {
			t.Errorf("ResolveLocale(%q) = %q, want %q", in, got, want)
		}
	}
	for s, want := range map[string]bool{"de": true, "de-DE": true, "es-419": true, "deu": true, "d": false, "de-D": false, "de-DEU": false, "1e-DE": false, "de_DE": false, "": false} {
		if ValidLocale(s) != want {
			t.Errorf("ValidLocale(%q)", s)
		}
	}
}

func TestLinkV1Messages(t *testing.T) {
	body, err := ExchangeRequestBody("exampleapp-alexa", "assert-1", testVerifier)
	if err != nil || string(body) != `{"clientId":"exampleapp-alexa","assertion":"assert-1","codeVerifier":"`+testVerifier+`"}` {
		t.Fatalf("exchange body %s, %v", body, err)
	}
	for _, bad := range [][3]string{{"", "a", testVerifier}, {"c", "", testVerifier}, {"c", "a b", testVerifier}, {"c", "a", "short"}} {
		if _, err := ExchangeRequestBody(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("exchange body for %q accepted", bad)
		}
	}
	ok := map[string]ExchangeReply{
		`{"userId":42,"apiKey":"sk_1"}`:             {UserID: "42", APIKey: "sk_1"},
		`{"userId":"u-7","apiKey":"sk_1","more":1}`: {UserID: "u-7", APIKey: "sk_1"},
		"  {\"userId\":1,\"apiKey\":\"k\"}\n":       {UserID: "1", APIKey: "k"},
	}
	for in, want := range ok {
		got, err := ParseExchangeReply([]byte(in))
		if err != nil || got != want {
			t.Errorf("ParseExchangeReply(%s) = %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{
		``, `[]`, `{}`, `{"userId":42}`, `{"apiKey":"k"}`, `{"userId":0,"apiKey":"k"}`, `{"userId":-1,"apiKey":"k"}`,
		`{"userId":1.5,"apiKey":"k"}`, `{"userId":true,"apiKey":"k"}`, `{"userId":1,"apiKey":""}`, `{"userId":1,"apiKey":"a b"}`,
		`{"userId":1,"apiKey":"k"} {}`, `{"userId":1,"apiKey":"k"}}`, `{"userId":"","apiKey":"k"}`, `{"userId":1,"apiKey":7}`,
	} {
		if _, err := ParseExchangeReply([]byte(in)); !errors.Is(err, ErrContract) {
			t.Errorf("ParseExchangeReply(%s) accepted", in)
		}
	}
	vok := map[string]VersionReply{
		`{"version":"1.2.3"}`:                                     {Version: "1.2.3"},
		`{"version":"1.2.3","timeZone":"Europe/Berlin"}`:          {Version: "1.2.3", TimeZone: "Europe/Berlin"},
		`{"version":"1.2.3","timeZone":"../../etc"}`:              {Version: "1.2.3"},
		`{"version":"1.2.3","timeZone":7}`:                        {Version: "1.2.3"},
		`{"version":"1.2.3","timeZone":"America/New_York","x":1}`: {Version: "1.2.3", TimeZone: "America/New_York"},
	}
	for in, want := range vok {
		got, err := ParseVersionReply([]byte(in))
		if err != nil || got != want {
			t.Errorf("ParseVersionReply(%s) = %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{``, `<html>`, `{}`, `{"version":""}`, `{"version":1}`, `{"version":"` + strings.Repeat("v", 129) + `"}`} {
		if _, err := ParseVersionReply([]byte(in)); !errors.Is(err, ErrContract) {
			t.Errorf("ParseVersionReply(%s) accepted", in)
		}
	}
	if !ValidAssertion("abc") || ValidAssertion("") || ValidAssertion(strings.Repeat("a", 4097)) {
		t.Error("ValidAssertion")
	}
}
