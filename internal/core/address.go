package core

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// The server address rules of ADR 0001, section 7. A user types the address of their own
// server; the bridge then calls it from the cloud. Everything here is a pure function: the
// name resolution and the connection are the job of an adapter, which applies CheckAddr to
// every address it is about to dial.

// AddressReason says why an address was refused, so the address page can show a hint.
type AddressReason string

// The reasons of NormalizeAddress and AddressPolicy.Check.
const (
	AddressEmpty        AddressReason = "empty"
	AddressNotHTTPS     AddressReason = "not_https"
	AddressUserInfo     AddressReason = "user_info"
	AddressHasPath      AddressReason = "has_path"
	AddressPort         AddressReason = "port"
	AddressIPLiteral    AddressReason = "ip_literal"
	AddressUnicode      AddressReason = "unicode"
	AddressHostSyntax   AddressReason = "host_syntax"
	AddressReservedName AddressReason = "reserved_name"
	AddressDenied       AddressReason = "denied"
	AddressNotAllowed   AddressReason = "not_allowed"
	AddressTooLong      AddressReason = "too_long"
	// AddressNotPublic is found at resolution: the name resolves to an address CheckAddr refuses.
	AddressNotPublic AddressReason = "not_public"
)

// AddressError is the refusal of an address with its reason.
type AddressError struct{ Reason AddressReason }

func (e *AddressError) Error() string { return "core: server address refused: " + string(e.Reason) }

func refuse(r AddressReason) error { return &AddressError{Reason: r} }

// Host length limits (RFC 1035).
const (
	maxLabelLen = 63
	maxHostLen  = 253
	// maxAddressInput bounds what the parser looks at at all.
	maxAddressInput = 1024
	defaultPort     = 443
)

// reservedSuffixes are names that never denote a public server (ADR 0001, section 7).
var reservedSuffixes = []string{
	"localhost", "local", "internal", "lan", "home.arpa", "test", "example", "invalid", "onion", "alt",
}

// Origin is the scheme, host and port of a user's server: always https, a lower-case ASCII
// host name (never an IP literal) and a port. The zero Origin is not valid.
type Origin struct {
	host string
	port int
}

// Host returns the host name.
func (o Origin) Host() string { return o.host }

// Port returns the port.
func (o Origin) Port() int { return o.port }

// IsZero reports whether o is the zero Origin.
func (o Origin) IsZero() bool { return o.host == "" }

// String returns the canonical form: "https://host" for port 443, "https://host:port" otherwise.
func (o Origin) String() string {
	if o.host == "" {
		return ""
	}
	if o.port == defaultPort {
		return "https://" + o.host
	}
	return "https://" + o.host + ":" + strconv.Itoa(o.port)
}

// HostPort returns "host:port" for a dialer.
func (o Origin) HostPort() string { return o.host + ":" + strconv.Itoa(o.port) }

// AddressPolicy holds the profile's rules for server addresses.
type AddressPolicy struct {
	// Ports lists the allowed ports.
	Ports []int
	// Allow, when not empty, lists the host suffixes that are allowed; every other host is refused.
	Allow []string
	// Deny lists host suffixes that are refused.
	Deny []string
	// MaxOriginLength caps the canonical origin, which bounds the length of every token.
	MaxOriginLength int
}

// NormalizeAddress turns what a user typed into an Origin, or refuses it with an
// *AddressError. It trims the input, adds "https://" when no scheme is given, lower-cases the
// host and strips one trailing dot. Only an origin is kept: a path other than "/", a query or
// a fragment is refused.
func NormalizeAddress(input string, p AddressPolicy) (Origin, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return Origin{}, refuse(AddressEmpty)
	}
	if len(s) > maxAddressInput {
		return Origin{}, refuse(AddressTooLong)
	}
	if !isASCII(s) {
		return Origin{}, refuse(AddressUnicode)
	}
	if i := strings.Index(s, "://"); i >= 0 {
		if !strings.EqualFold(s[:i], "https") {
			return Origin{}, refuse(AddressNotHTTPS)
		}
	} else {
		if hasOtherScheme(s) {
			return Origin{}, refuse(AddressNotHTTPS)
		}
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" {
		return Origin{}, refuse(AddressHostSyntax)
	}
	if u.User != nil {
		return Origin{}, refuse(AddressUserInfo)
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s, "#") {
		return Origin{}, refuse(AddressHasPath)
	}
	o, err := originFromParts(u.Hostname(), u.Port(), strings.HasSuffix(u.Host, ":"))
	if err != nil {
		return Origin{}, err
	}
	return o, p.Check(o)
}

// hasOtherScheme reports whether s starts with a scheme such as "http:" or "ftp:" without
// "//" (a host name followed by a port, "host:8443", is not a scheme).
func hasOtherScheme(s string) bool {
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return false
	}
	rest := s[i+1:]
	if rest == "" {
		return false
	}
	// "host:443" or "host:443/" is a port; anything else after the colon is a scheme's body.
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	_, err := strconv.Atoi(rest[:end])
	return err != nil
}

// originFromParts checks a host and a port and builds the Origin.
func originFromParts(host, port string, emptyPort bool) (Origin, error) {
	if host == "" {
		return Origin{}, refuse(AddressHostSyntax)
	}
	if strings.HasPrefix(host, "[") || strings.Contains(host, ":") {
		return Origin{}, refuse(AddressIPLiteral)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return Origin{}, refuse(AddressIPLiteral)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if reason, ok := checkHostName(host); !ok {
		return Origin{}, refuse(reason)
	}
	n := defaultPort
	if emptyPort {
		return Origin{}, refuse(AddressPort)
	}
	if port != "" {
		v, err := strconv.Atoi(port)
		if err != nil || v < 1 || v > 65535 || strconv.Itoa(v) != port {
			return Origin{}, refuse(AddressPort)
		}
		n = v
	}
	return Origin{host: host, port: n}, nil
}

// checkHostName applies the syntax rules to a lower-case host without a trailing dot.
func checkHostName(host string) (AddressReason, bool) {
	if len(host) > maxHostLen {
		return AddressHostSyntax, false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return AddressHostSyntax, false
	}
	for _, l := range labels {
		if l == "" || len(l) > maxLabelLen || l[0] == '-' || l[len(l)-1] == '-' {
			return AddressHostSyntax, false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return AddressHostSyntax, false
			}
		}
	}
	// A top-level label of digits only is no name: it is how "127.1" or "0x7f.1" would sneak
	// an address past the IP literal check.
	tld := labels[len(labels)-1]
	if strings.Trim(tld, "0123456789") == "" || strings.HasPrefix(tld, "0x") {
		return AddressIPLiteral, false
	}
	for _, s := range reservedSuffixes {
		if hasSuffixLabel(host, s) {
			return AddressReservedName, false
		}
	}
	return "", true
}

// hasSuffixLabel reports whether host is suffix or ends with "." + suffix.
func hasSuffixLabel(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

// Check applies the profile's rules to an origin: the port list, the allow and deny lists and
// the length cap. NormalizeAddress calls it; so does every reader of an origin from a token,
// because the profile may have changed since the token was sealed.
func (p AddressPolicy) Check(o Origin) error {
	if o.IsZero() {
		return refuse(AddressEmpty)
	}
	portOK := false
	for _, allowed := range p.Ports {
		if o.port == allowed {
			portOK = true
		}
	}
	if !portOK {
		return refuse(AddressPort)
	}
	for _, d := range p.Deny {
		if hasSuffixLabel(o.host, d) {
			return refuse(AddressDenied)
		}
	}
	if len(p.Allow) > 0 {
		ok := false
		for _, a := range p.Allow {
			if hasSuffixLabel(o.host, a) {
				ok = true
			}
		}
		if !ok {
			return refuse(AddressNotAllowed)
		}
	}
	if p.MaxOriginLength <= 0 || len(o.String()) > p.MaxOriginLength {
		return refuse(AddressTooLong)
	}
	return nil
}

// ParseOrigin reads an origin in its canonical form (Origin.String) and nothing else. It is
// how an origin comes back out of a token; it applies the syntax rules but not a policy.
func ParseOrigin(s string) (Origin, error) {
	rest, ok := strings.CutPrefix(s, "https://")
	if !ok || rest == "" || len(s) > maxAddressInput || !isASCII(s) {
		return Origin{}, refuse(AddressHostSyntax)
	}
	host, port, hasPort := strings.Cut(rest, ":")
	if !hasPort {
		port = ""
	} else if port == "" {
		return Origin{}, refuse(AddressPort)
	}
	o, err := originFromParts(host, port, false)
	if err != nil {
		return Origin{}, err
	}
	if o.String() != s {
		return Origin{}, refuse(AddressHostSyntax)
	}
	return o, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// AddrError is the refusal of a resolved address.
type AddrError struct{ Addr netip.Addr }

func (e *AddrError) Error() string { return "core: address is not public" }

// refusedV4 are the IPv4 ranges that never denote a public server.
var refusedV4 = mustPrefixes(
	"0.0.0.0/8",       // "this network", unspecified
	"10.0.0.0/8",      // private (RFC 1918)
	"100.64.0.0/10",   // shared address space (RFC 6598)
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, instance metadata
	"172.16.0.0/12",   // private (RFC 1918)
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation (TEST-NET-1)
	"192.88.99.0/24",  // 6to4 relay anycast (deprecated)
	"192.168.0.0/16",  // private (RFC 1918)
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation (TEST-NET-2)
	"203.0.113.0/24",  // documentation (TEST-NET-3)
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, includes the limited broadcast address
)

// IPv6 ranges with special handling.
var (
	globalUnicastV6 = netip.MustParsePrefix("2000::/3")
	nat64V6         = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourV6     = netip.MustParsePrefix("2002::/16")
	teredoV6        = netip.MustParsePrefix("2001::/32")
	refusedV6       = mustPrefixes(
		"2001:2::/48",   // benchmarking
		"2001:10::/28",  // ORCHID (deprecated)
		"2001:20::/28",  // ORCHIDv2
		"2001:db8::/32", // documentation
		"3fff::/20",     // documentation (RFC 9637)
		"5f00::/16",     // SRv6 SIDs
	)
)

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// CheckAddr returns nil when a is a public unicast address a server may have, and an
// *AddrError otherwise. Refused: unspecified, loopback, private, shared, link-local (including
// the instance metadata address), unique local, multicast, broadcast, documentation and
// benchmarking ranges, 0.0.0.0/8 and 240.0.0.0/4, every IPv6 address outside 2000::/3 except
// NAT64, and any address with a zone. An IPv4 address embedded in an IPv4-mapped, NAT64, 6to4
// or Teredo address is checked as IPv4.
func CheckAddr(a netip.Addr) error {
	if !a.IsValid() || a.Zone() != "" {
		return &AddrError{Addr: a}
	}
	if a.Is4In6() {
		return checkV4(a.Unmap(), a)
	}
	if a.Is4() {
		return checkV4(a, a)
	}
	b := a.As16()
	switch {
	case nat64V6.Contains(a):
		return checkV4(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), a)
	case !globalUnicastV6.Contains(a):
		return &AddrError{Addr: a}
	case sixToFourV6.Contains(a):
		return checkV4(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), a)
	case teredoV6.Contains(a):
		// RFC 4380: the server's IPv4 address follows the prefix, the client's is stored
		// with every bit inverted in the last 32 bits. Both must be public.
		if err := checkV4(netip.AddrFrom4([4]byte{b[4], b[5], b[6], b[7]}), a); err != nil {
			return err
		}
		return checkV4(netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]}), a)
	}
	for _, p := range refusedV6 {
		if p.Contains(a) {
			return &AddrError{Addr: a}
		}
	}
	return nil
}

func checkV4(v4, original netip.Addr) error {
	for _, p := range refusedV4 {
		if p.Contains(v4) {
			return &AddrError{Addr: original}
		}
	}
	return nil
}
