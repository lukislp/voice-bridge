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

func TestSlotValue(t *testing.T) {
	r := SkillRequest{Slots: map[string]Slot{"Query": {Value: "linear algebra"}}}
	if r.SlotValue("Query") != "linear algebra" || r.SlotValue("Missing") != "" || (SkillRequest{}).SlotValue("x") != "" {
		t.Error("SlotValue")
	}
}
