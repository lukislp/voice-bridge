package core

import "testing"

func TestSameOriginSubmit(t *testing.T) {
	const host = "voice.example.org"
	tests := []struct {
		name, origin, site string
		want               bool
	}{
		{"own origin", "https://voice.example.org", "", true},
		{"own origin, same-origin", "https://voice.example.org", "same-origin", true},
		{"own origin wins over a cross-site hint", "https://voice.example.org", "cross-site", true},
		{"foreign origin", "https://evil.example.com", "same-origin", false},
		{"foreign origin, no hint", "https://evil.example.com", "", false},
		{"sibling host", "https://other.example.org", "", false},
		{"subdomain of the host", "https://a.voice.example.org", "", false},
		{"http scheme", "http://voice.example.org", "", false},
		{"explicit port", "https://voice.example.org:8443", "", false},
		{"trailing slash", "https://voice.example.org/", "", false},
		{"opaque origin", "null", "same-origin", false},
		{"no origin, same-origin", "", "same-origin", true},
		{"no origin, cross-site", "", "cross-site", false},
		{"no origin, same-site", "", "same-site", false},
		{"no origin, none", "", "none", false},
		{"no origin, odd case", "", "Same-Origin", false},
		{"no headers", "", "", false},
	}
	for _, tt := range tests {
		if got := SameOriginSubmit(host, tt.origin, tt.site); got != tt.want {
			t.Errorf("%s: SameOriginSubmit(%q, %q) = %v, want %v", tt.name, tt.origin, tt.site, got, tt.want)
		}
	}
}
