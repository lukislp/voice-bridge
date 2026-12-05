// Package safehttp is the guarded HTTP client toward users' servers (ADR 0001, section 7). It
// implements ports.Upstream.
//
// A user types the address of their server; the bridge then calls it from the cloud. This
// client therefore dials only addresses that pass core.CheckAddr, and it checks them inside
// its own DialContext, at connect time: it resolves the name, refuses the host if any address
// is not public, and dials the checked address itself, so no second resolution can rebind the
// name between check and use. It speaks TLS 1.2 or newer against the system roots with SNI set
// to the host, takes no proxy from the environment, never follows a redirect (a 3xx is a
// failure), caps every answer and bounds every call with a timeout. Errors never carry the
// address, the key or the answer.
package safehttp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Defaults of a client.
const (
	defaultDialTimeout = 3 * time.Second
	defaultTimeout     = 3 * time.Second
	// transportCeiling bounds the TLS handshake and the wait for the response headers. It is only
	// a backstop: every call carries its own deadline (ports.ServerCall.Timeout, the profile's
	// server_call_ms), which is what applies. A fixed 3 s here used to cut a 4.5 s call short.
	transportCeiling = 8 * time.Second
	maxAddrsPerHost  = 16
	userAgent        = "voice-bridge"
)

// errRefused marks a dial that the address rules refused.
var errRefused = errors.New("safehttp: address refused")

// errBadCall marks a call the client refuses before any network activity.
var errBadCall = errors.New("safehttp: invalid call")

// Dialer opens a connection to a checked address. *net.Dialer is one.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Options configure a Client.
type Options struct {
	// Resolver resolves host names; required.
	Resolver ports.Resolver
	// Dialer connects to checked addresses; nil uses a net.Dialer.
	Dialer Dialer
	// RootCAs replaces the system roots; nil uses the system roots. Tests only.
	RootCAs *x509.CertPool
}

// Client is a ports.Upstream. It is safe for concurrent use.
type Client struct {
	resolver ports.Resolver
	dialer   Dialer
	http     *http.Client
}

// New builds a client.
func New(opts Options) (*Client, error) {
	if opts.Resolver == nil {
		return nil, errors.New("safehttp: a resolver is required")
	}
	c := &Client{resolver: opts.Resolver, dialer: opts.Dialer}
	if c.dialer == nil {
		c.dialer = &net.Dialer{Timeout: defaultDialTimeout}
	}
	transport := &http.Transport{
		Proxy:                  nil, // never a proxy from the environment
		DialContext:            c.dial,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: opts.RootCAs},
		TLSHandshakeTimeout:    transportCeiling,
		ResponseHeaderTimeout:  transportCeiling,
		MaxIdleConns:           16,
		MaxIdleConnsPerHost:    2,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		ForceAttemptHTTP2:      true,
	}
	c.http = &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // a redirect is answered as it is, and refused below
		},
	}
	return c, nil
}

// dial resolves host, checks every address and dials a checked one.
func (c *Client) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errRefused
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, errRefused
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil, errRefused // an origin never carries an IP literal
	}
	addrs, err := c.resolver.LookupNetIP(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, errors.New("safehttp: name not resolved")
	}
	if len(addrs) > maxAddrsPerHost {
		addrs = addrs[:maxAddrsPerHost]
	}
	// One refused address refuses the host (ADR 0001, section 7).
	for _, a := range addrs {
		if core.CheckAddr(a) != nil {
			return nil, errRefused
		}
	}
	for _, a := range addrs {
		conn, err := c.dialer.DialContext(ctx, network, netip.AddrPortFrom(a.Unmap(), uint16(port)).String())
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errors.New("safehttp: connection failed")
}

// Call implements ports.Upstream.
func (c *Client) Call(ctx context.Context, call ports.ServerCall) (ports.ServerReply, error) {
	if call.Origin.IsZero() || !core.ValidServerPath(call.Path) ||
		(call.Method != http.MethodGet && call.Method != http.MethodPost) || call.MaxResponseBytes <= 0 {
		return ports.ServerReply{}, fmt.Errorf("%w: %w", ports.ErrServerUnreachable, errBadCall)
	}
	timeout := call.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := call.Origin.String() + call.Path
	if len(call.Query) > 0 {
		target += "?" + call.Query.Encode()
	}
	var body io.Reader
	if call.Body != nil {
		body = bytes.NewReader(call.Body)
	}
	req, err := http.NewRequestWithContext(ctx, call.Method, target, body)
	if err != nil {
		return ports.ServerReply{}, fmt.Errorf("%w: %w", ports.ErrServerUnreachable, errBadCall)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if call.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if call.APIKey != "" {
		req.Header.Set(call.APIKeyHeader, call.APIKey)
	}
	// The target is a user's server by design (ADR 0001, section 7). The guard is the dialer:
	// every resolved address passes core.CheckAddr at connect time, and only that address is
	// dialed. Static analysis cannot see a guard inside DialContext (CodeQL go/request-forgery).
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, errRefused) {
			return ports.ServerReply{}, ports.ErrAddressRefused
		}
		return ports.ServerReply{}, ports.ErrServerUnreachable // no detail: it would name the address
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return ports.ServerReply{}, ports.ErrServerUnreachable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, call.MaxResponseBytes+1))
	if err != nil {
		return ports.ServerReply{}, ports.ErrServerUnreachable
	}
	if int64(len(data)) > call.MaxResponseBytes {
		return ports.ServerReply{}, ports.ErrReplyTooLarge
	}
	return ports.ServerReply{Status: resp.StatusCode, Header: firstValues(resp.Header), Body: data}, nil
}

// firstValues flattens response headers to their first value, under the canonical names.
func firstValues(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}
