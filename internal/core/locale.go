package core

import "strings"

// Locale resolution (ADR 0001, section 9.2): an exact match of a supported locale, else the
// first supported locale of the same language, else the fallback. The skill formats dates and
// numbers for the resolved locale.

// ValidLocale reports whether s has the shape "ll" or "ll-CC": a language of two or three
// ASCII letters, optionally followed by a region of two letters or three digits.
func ValidLocale(s string) bool {
	lang, region, hasRegion := strings.Cut(s, "-")
	if len(lang) < 2 || len(lang) > 3 || !allLetters(lang) {
		return false
	}
	if !hasRegion {
		return true
	}
	return (len(region) == 2 && allLetters(region)) || (len(region) == 3 && allDigits(region))
}

// ResolveLocale returns the supported locale to answer a request in. supported must be valid
// locales; fallback must be one of them.
func ResolveLocale(requested string, supported []string, fallback string) string {
	if ValidLocale(requested) {
		for _, s := range supported {
			if strings.EqualFold(s, requested) {
				return s
			}
		}
		lang, _, _ := strings.Cut(requested, "-")
		for _, s := range supported {
			if l, _, _ := strings.Cut(s, "-"); strings.EqualFold(l, lang) {
				return s
			}
		}
	}
	return fallback
}

func allLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return s != ""
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}
