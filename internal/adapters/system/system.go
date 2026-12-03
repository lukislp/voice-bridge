// Package system holds the adapters to the host: the wall clock, the operating system's
// random source and the system resolver.
package system

import (
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/netip"
	"time"
)

// Clock is the wall clock. It implements ports.Clock.
type Clock struct{}

// Now returns the current time in UTC.
func (Clock) Now() time.Time { return time.Now().UTC() }

// Random returns the source of randomness for nonces: the operating system's CSPRNG.
func Random() io.Reader { return rand.Reader }

// Resolver is the system resolver. It implements ports.Resolver.
type Resolver struct{}

// LookupNetIP returns the IPv4 and IPv6 addresses of host.
func (Resolver) LookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}
