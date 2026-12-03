package core

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

func TestBrowserBinding(t *testing.T) {
	cookie, digest, err := NewBrowserBinding(&counter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cookie) != 43 || strings.ContainsAny(cookie, "+/=") {
		t.Fatalf("cookie %q is not 43 base64url characters", cookie)
	}
	other, otherDigest, _ := NewBrowserBinding(&counter{n: 100})
	tests := []struct {
		name   string
		digest [sha256.Size]byte
		cookie string
		want   bool
	}{
		{"own cookie", digest, cookie, true},
		{"another browser's cookie", digest, other, false},
		{"other digest", otherDigest, cookie, false},
		{"no cookie", digest, "", false},
		{"cookie of the wrong length", digest, cookie[:42], false},
		{"cookie with padding", digest, cookie + "=", false},
		{"cookie not base64url", digest, strings.Repeat("!", 43), false},
		{"the digest itself as cookie", digest, encodeB64(digest[:])[:43], false},
		{"empty digest", [sha256.Size]byte{}, cookie, false},
	}
	for _, tt := range tests {
		if got := BindingMatches(tt.digest, tt.cookie); got != tt.want {
			t.Errorf("%s: BindingMatches = %v", tt.name, got)
		}
	}
	if _, _, err := NewBrowserBinding(failingReader{}); !errors.Is(err, ErrNoRandomness) {
		t.Errorf("failing randomness: %v", err)
	}
}

func TestLinkStateCarriesTheBinding(t *testing.T) {
	s := testSealer(t)
	cookie, digest, _ := NewBrowserBinding(&counter{n: 7})
	tok, _, err := s.SealLinkState(LinkState{AssistantState: "x", CodeChallenge: testChallenge,
		Origin: mustOrigin(t, "https://srv.example.org"), BrowserBinding: digest}, epoch, &counter{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tok, cookie) {
		t.Error("the cookie value appears in the state")
	}
	st, err := s.OpenLinkState(tok, epoch)
	if err != nil {
		t.Fatal(err)
	}
	if !BindingMatches(st.BrowserBinding, cookie) {
		t.Error("the opened state does not match its own cookie")
	}
}
