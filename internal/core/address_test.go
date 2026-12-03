package core

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

var policy443 = AddressPolicy{Ports: []int{443}, MaxOriginLength: 200}

func reasonOf(err error) AddressReason {
	var ae *AddressError
	if errors.As(err, &ae) {
		return ae.Reason
	}
	return ""
}

func TestNormalizeAddressAccepts(t *testing.T) {
	tests := []struct{ in, want string }{
		{"study.example.org", "https://study.example.org"},
		{"  study.example.org  ", "https://study.example.org"},
		{"https://study.example.org", "https://study.example.org"},
		{"HTTPS://Study.Example.ORG/", "https://study.example.org"},
		{"study.example.org.", "https://study.example.org"},
		{"https://study.example.org:443", "https://study.example.org"},
		{"study.example.org:443/", "https://study.example.org"},
		{"xn--bcher-kva.example", ""}, // the reserved TLD example
		{"xn--bcher-kva.de", "https://xn--bcher-kva.de"},
		{"a-b.c-d.co.uk", "https://a-b.c-d.co.uk"},
		{"1.example.org", "https://1.example.org"},
	}
	for _, tt := range tests {
		o, err := NormalizeAddress(tt.in, policy443)
		if tt.want == "" {
			if err == nil {
				t.Errorf("%q accepted as %s", tt.in, o)
			}
			continue
		}
		if err != nil || o.String() != tt.want {
			t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", tt.in, o, err, tt.want)
		}
	}
}

func TestNormalizeAddressRefuses(t *testing.T) {
	long := strings.Repeat("a", 63)
	tests := []struct {
		in   string
		want AddressReason
	}{
		{"", AddressEmpty},
		{"   ", AddressEmpty},
		// Scheme: https only.
		{"http://study.example.org", AddressNotHTTPS},
		{"ftp://study.example.org", AddressNotHTTPS},
		{"HTTP://study.example.org", AddressNotHTTPS},
		{"javascript:alert(1)", AddressNotHTTPS},
		{"file:///etc/passwd", AddressNotHTTPS},
		{"gopher://x.example.org", AddressNotHTTPS},
		// User info.
		{"https://user@study.example.org", AddressUserInfo},
		{"https://user:pw@study.example.org", AddressUserInfo},
		{"user@study.example.org", AddressUserInfo},
		// Path, query, fragment.
		{"https://study.example.org/api", AddressHasPath},
		{"https://study.example.org?x=1", AddressHasPath},
		{"https://study.example.org/#frag", AddressHasPath},
		{"https://study.example.org?", AddressHasPath},
		// Ports: 443 only (decision Q2).
		{"https://study.example.org:8443", AddressPort},
		{"study.example.org:80", AddressPort},
		{"https://study.example.org:0", AddressPort},
		{"https://study.example.org:0443", AddressPort},
		{"https://study.example.org:65536", AddressPort},
		{"https://study.example.org:", AddressPort},
		// IP literals, v4 and v6, and the forms that hide one.
		{"https://127.0.0.1", AddressIPLiteral},
		{"8.8.8.8", AddressIPLiteral},
		{"https://[::1]", AddressIPLiteral},
		{"https://[2001:4860:4860::8888]", AddressIPLiteral},
		{"https://[::ffff:127.0.0.1]", AddressIPLiteral},
		{"https://[fe80::1%25eth0]", AddressIPLiteral},
		{"https://127.1", AddressIPLiteral},
		{"https://0x7f.0.0.1", AddressIPLiteral},
		{"https://169.254.169.254", AddressIPLiteral},
		{"https://2130706433", AddressHostSyntax},
		{"https://0x7f000001", AddressHostSyntax},
		// Host syntax.
		{"localhost", AddressHostSyntax}, // one label
		{"https://-bad.example.org", AddressHostSyntax},
		{"https://bad-.example.org", AddressHostSyntax},
		{"https://a..example.org", AddressHostSyntax},
		{"https://under_score.example.org", AddressHostSyntax},
		{"https://" + long + "a.example.org", AddressHostSyntax},
		{"https://" + strings.Repeat(long+".", 4) + "org", AddressHostSyntax},
		{"https://exa mple.org", AddressHostSyntax},
		// Unicode is refused with a hint (no IDNA library in the core).
		{"https://bücher.de", AddressUnicode},
		{"https://example.org\u202e", AddressUnicode},
		{"https://study.example.org\x00", AddressUnicode},
		// Reserved names.
		{"localhost.localhost", AddressReservedName},
		{"server.localhost", AddressReservedName},
		{"nas.local", AddressReservedName},
		{"db.internal", AddressReservedName},
		{"router.lan", AddressReservedName},
		{"printer.home.arpa", AddressReservedName},
		{"x.test", AddressReservedName},
		{"x.example", AddressReservedName},
		{"x.invalid", AddressReservedName},
		{"hidden.onion", AddressReservedName},
		{"x.alt", AddressReservedName},
		{"X.LOCAL.", AddressReservedName},
		// Too long overall.
		{strings.Repeat("a", maxAddressInput+1), AddressTooLong},
	}
	for _, tt := range tests {
		_, err := NormalizeAddress(tt.in, policy443)
		if got := reasonOf(err); got != tt.want {
			t.Errorf("NormalizeAddress(%q) reason = %q (%v), want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestAddressPolicy(t *testing.T) {
	p := AddressPolicy{Ports: []int{443, 8443}, Allow: []string{"example.org"}, Deny: []string{"bad.example.org"}, MaxOriginLength: 40}
	tests := []struct {
		in   string
		want AddressReason
	}{
		{"a.example.org", ""},
		{"example.org", ""},
		{"a.example.org:8443", ""},
		{"a.example.org:9443", AddressPort},
		{"x.bad.example.org", AddressDenied},
		{"bad.example.org", AddressDenied},
		{"notexample.org", AddressNotAllowed},
		{"a.example.com", AddressNotAllowed},
		{"a-very-long-name-for-a-server.example.org", AddressTooLong},
	}
	for _, tt := range tests {
		_, err := NormalizeAddress(tt.in, p)
		if got := reasonOf(err); got != tt.want {
			t.Errorf("%q: reason %q, want %q", tt.in, got, tt.want)
		}
	}
	if reasonOf(policy443.Check(Origin{})) != AddressEmpty {
		t.Error("zero origin")
	}
	if reasonOf(AddressPolicy{Ports: []int{443}}.Check(mustOrigin(t, "https://a.example.org"))) != AddressTooLong {
		t.Error("a policy without a length cap must refuse")
	}
}

func TestParseOrigin(t *testing.T) {
	for s, ok := range map[string]bool{
		"https://a.example.org":       true,
		"https://a.example.org:8443":  true,
		"https://a.example.org:443":   false, // not canonical
		"https://A.example.org":       false,
		"https://a.example.org/":      false,
		"https://a.example.org.":      false,
		"http://a.example.org":        false,
		"https://":                    false,
		"https://a.example.org:":      false,
		"https://127.0.0.1":           false,
		"https://[::1]":               false,
		"https://a.local":             false,
		"https://user@a.example.org":  false,
		"https://a.example.org:99999": false,
	} {
		o, err := ParseOrigin(s)
		if (err == nil) != ok {
			t.Errorf("ParseOrigin(%q) = %v, %v", s, o, err)
		}
		if ok && o.String() != s {
			t.Errorf("round trip %q -> %q", s, o)
		}
	}
	o := mustOrigin(t, "https://a.example.org:8443")
	if o.Host() != "a.example.org" || o.Port() != 8443 || o.HostPort() != "a.example.org:8443" {
		t.Errorf("accessors %v", o)
	}
	if (Origin{}).String() != "" || !(Origin{}).IsZero() {
		t.Error("zero origin")
	}
}

func TestCheckAddr(t *testing.T) {
	refused := []string{
		// IPv4 special ranges.
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.255",
		"127.0.0.1", "127.255.255.254", "169.254.169.254", "169.254.0.1", "172.16.0.1", "172.31.255.255",
		"192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.1.1", "198.18.0.1", "198.19.255.255",
		"198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.250", "240.0.0.1", "255.255.255.255",
		// IPv6 special ranges.
		"::", "::1", "fe80::1", "febf::1", "fc00::1", "fd12:3456::1", "ff02::1", "ff05::2",
		"fec0::1", "100::1", "2001:db8::1", "2001:2::1", "2001:10::1", "2001:20::1", "3fff::1", "5f00::1",
		"::127.0.0.1", // IPv4-compatible (deprecated)
		// IPv4-mapped: checked as IPv4.
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:0.0.0.0",
		// NAT64 with an embedded private address.
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b::a9fe:a9fe",
		"64:ff9b:1::1", // local-use NAT64
		// 6to4 with an embedded private address.
		"2002:7f00:1::1", "2002:a00:1::1", "2002:c0a8:101::1",
		// Teredo: server 127.0.0.1, or the client (inverted) 127.0.0.1 = 80ff:fffe.
		"2001:0:7f00:1::1", "2001:0:808:808::80ff:fffe", "2001:0:808:808::f5ff:fffe",
	}
	for _, s := range refused {
		a := netip.MustParseAddr(s)
		if err := CheckAddr(a); err == nil {
			t.Errorf("CheckAddr(%s) accepted", s)
		} else {
			var ae *AddrError
			if !errors.As(err, &ae) || ae.Error() == "" {
				t.Errorf("CheckAddr(%s): %v is not an *AddrError", s, err)
			}
		}
	}
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34", "100.63.255.255", "100.128.0.0", "172.15.255.255", "172.32.0.0",
		"192.167.255.255", "192.169.0.0", "198.17.255.255", "198.20.0.0", "223.255.255.255",
		"2001:4860:4860::8888", "2606:4700:4700::1111", "2a00:1450:4001::1",
		"::ffff:8.8.8.8", "64:ff9b::808:808", "2002:808:808::1",
		"2001:0:808:808::f7f7:f7f7", // Teredo, server 8.8.8.8, client 8.8.8.8
	}
	for _, s := range allowed {
		if err := CheckAddr(netip.MustParseAddr(s)); err != nil {
			t.Errorf("CheckAddr(%s) = %v, want accepted", s, err)
		}
	}
	if CheckAddr(netip.Addr{}) == nil {
		t.Error("the zero address was accepted")
	}
	if CheckAddr(netip.MustParseAddr("2001:4860:4860::8888%eth0")) == nil {
		t.Error("an address with a zone was accepted")
	}
}

func TestHasOtherScheme(t *testing.T) {
	for s, want := range map[string]bool{
		"host:443": false, "host:443/": false, "host": false, "host:": false, "mailto:x": true, "data:text": true,
	} {
		if got := hasOtherScheme(s); got != want {
			t.Errorf("hasOtherScheme(%q) = %v", s, got)
		}
	}
}
