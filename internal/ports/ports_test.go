package ports

import (
	"errors"
	"strings"
	"testing"
)

func TestValidKeyType(t *testing.T) {
	for s, want := range map[string]bool{
		KeyTypeLink: true, KeyTypeToken: true, KeyTypeClientSecret: true, "a1": true,
		"": false, "-a": false, "a-": false, "a--b": false, "A": false, "a_b": false, "../x": false,
		strings.Repeat("a", 64): true, strings.Repeat("a", 65): false,
	} {
		if got := ValidKeyType(s); got != want {
			t.Errorf("ValidKeyType(%q) = %v", s, got)
		}
	}
}

func TestAddressRefusedIsUnreachable(t *testing.T) {
	if !errors.Is(ErrAddressRefused, ErrServerUnreachable) || errors.Is(ErrServerUnreachable, ErrAddressRefused) {
		t.Error("ErrAddressRefused must wrap ErrServerUnreachable, not the other way round")
	}
}

func TestReplyTooLargeIsUnreachable(t *testing.T) {
	if !errors.Is(ErrReplyTooLarge, ErrServerUnreachable) || errors.Is(ErrServerUnreachable, ErrReplyTooLarge) ||
		errors.Is(ErrReplyTooLarge, ErrAddressRefused) {
		t.Error("ErrReplyTooLarge must wrap ErrServerUnreachable only")
	}
}

func TestHeaderValue(t *testing.T) {
	r := ServerReply{Header: map[string]string{"X-Total-Count": "7", "Content-Type": "application/json"}}
	for name, want := range map[string]string{
		"X-Total-Count": "7", "x-total-count": "7", "CONTENT-TYPE": "application/json", "X-Missing": "",
	} {
		if got := r.HeaderValue(name); got != want {
			t.Errorf("HeaderValue(%q) = %q, want %q", name, got, want)
		}
	}
	if (ServerReply{}).HeaderValue("X-Total-Count") != "" {
		t.Error("a reply without headers has no header value")
	}
}

func TestSlotValue(t *testing.T) {
	r := SkillRequest{Slots: map[string]Slot{"Query": {Value: "linear algebra"}}}
	if r.SlotValue("Query") != "linear algebra" || r.SlotValue("Missing") != "" || (SkillRequest{}).SlotValue("x") != "" {
		t.Error("SlotValue")
	}
}
