package safehttp

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// publicIP is a public address the fake resolver hands out; the fake dialer connects to the
// test server instead, so no real network is touched.
var publicIP = netip.MustParseAddr("93.184.216.34")

// fakeResolver answers from a list of answers, one per lookup (the last repeats).
type fakeResolver struct {
	mu      sync.Mutex
	answers [][]netip.Addr
	err     error
	calls   int
}

func (r *fakeResolver) LookupNetIP(_ context.Context, _ string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	i := min(r.calls-1, len(r.answers)-1)
	return r.answers[i], nil
}

// fakeDialer records the addresses it was asked for and connects to target.
type fakeDialer struct {
	mu     sync.Mutex
	target string
	asked  []string
}

func (d *fakeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.asked = append(d.asked, address)
	d.mu.Unlock()
	var nd net.Dialer
	return nd.DialContext(ctx, network, d.target)
}

func (d *fakeDialer) addresses() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.asked...)
}

type fixture struct {
	srv      *httptest.Server
	resolver *fakeResolver
	dialer   *fakeDialer
	client   *Client
	hits     atomic.Int32
	last     atomic.Pointer[http.Request]
	body     atomic.Pointer[string]
}

// newFixture starts a TLS test server (its certificate is valid for example.com) without
// keep-alive, so every call dials again.
func newFixture(t *testing.T, handler http.HandlerFunc, answers ...[]netip.Addr) *fixture {
	t.Helper()
	f := &fixture{}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		s := string(b)
		f.body.Store(&s)
		f.last.Store(r)
		if handler != nil {
			handler(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	f.srv.Config.SetKeepAlivesEnabled(false)
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	if len(answers) == 0 {
		answers = [][]netip.Addr{{publicIP}}
	}
	f.resolver = &fakeResolver{answers: answers}
	f.dialer = &fakeDialer{target: f.srv.Listener.Addr().String()}
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	c, err := New(Options{Resolver: f.resolver, Dialer: f.dialer, RootCAs: pool})
	if err != nil {
		t.Fatal(err)
	}
	f.client = c
	return f
}

func origin(t *testing.T, s string) core.Origin {
	t.Helper()
	o, err := core.ParseOrigin(s)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func get(t *testing.T, path string) ports.ServerCall {
	return ports.ServerCall{Method: http.MethodGet, Origin: origin(t, "https://example.com"), Path: path,
		MaxResponseBytes: 4096, Timeout: 2 * time.Second}
}

func TestCallSucceeds(t *testing.T) {
	f := newFixture(t, nil)
	call := get(t, "/api/notes/search")
	call.Query = url.Values{"q": {"a b&c"}}
	call.APIKeyHeader, call.APIKey = "X-Api-Key", "sk_secret"
	reply, err := f.client.Call(context.Background(), call)
	if err != nil || reply.Status != http.StatusOK || string(reply.Body) != `{"ok":true}` {
		t.Fatalf("reply %+v, %v", reply, err)
	}
	r := f.last.Load()
	if r.URL.Path != "/api/notes/search" || r.URL.Query().Get("q") != "a b&c" || r.Header.Get("X-Api-Key") != "sk_secret" ||
		r.Header.Get("Accept") != "application/json" || r.Host != "example.com" {
		t.Errorf("request %s %v host %s", r.URL, r.Header, r.Host)
	}
	if r.TLS == nil || r.TLS.ServerName != "example.com" {
		t.Error("TLS without SNI of the host")
	}
	// The dialer got the checked IP literal and the port of the origin, never a name: the
	// connection cannot resolve the name a second time.
	if got := f.dialer.addresses(); len(got) != 1 || got[0] != "93.184.216.34:443" {
		t.Errorf("dialed %v", got)
	}

	post := get(t, "/api/notes")
	post.Method, post.Body = http.MethodPost, []byte(`{"title":"x"}`)
	if _, err := f.client.Call(context.Background(), post); err != nil {
		t.Fatal(err)
	}
	if r := f.last.Load(); r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || *f.body.Load() != `{"title":"x"}` {
		t.Errorf("post %s %v", r.Method, r.Header)
	}
	if r := f.last.Load(); r.Header.Get("X-Api-Key") != "" {
		t.Error("a key was sent without being asked for")
	}
}

func TestEveryRefusedAddressIsNeverDialed(t *testing.T) {
	for _, s := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.5.4", "192.168.0.10", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"::1", "fe80::1", "fd00::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "64:ff9b::a9fe:a9fe",
		"2002:a9fe:a9fe::1", "2001:0:7f00:1::1", "ff02::1", "224.0.0.251", "255.255.255.255",
	} {
		t.Run(s, func(t *testing.T) {
			f := newFixture(t, nil, []netip.Addr{netip.MustParseAddr(s)})
			_, err := f.client.Call(context.Background(), get(t, "/api/system/version"))
			if !errors.Is(err, ports.ErrAddressRefused) || !errors.Is(err, ports.ErrServerUnreachable) {
				t.Fatalf("err = %v, want ErrAddressRefused", err)
			}
			if len(f.dialer.addresses()) != 0 || f.hits.Load() != 0 {
				t.Error("a refused address was dialed")
			}
		})
	}
}

func TestOneRefusedAddressRefusesTheHost(t *testing.T) {
	f := newFixture(t, nil, []netip.Addr{publicIP, netip.MustParseAddr("10.0.0.1")})
	if _, err := f.client.Call(context.Background(), get(t, "/x")); !errors.Is(err, ports.ErrAddressRefused) {
		t.Fatalf("err = %v", err)
	}
	if len(f.dialer.addresses()) != 0 {
		t.Error("dialed although one address is private")
	}
}

func TestDNSRebindingIsCaughtAtConnectTime(t *testing.T) {
	// The name is public at the first lookup and private at the second: the check runs at
	// every connection, so the second call is refused although the origin is the same.
	f := newFixture(t, nil, []netip.Addr{publicIP}, []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if _, err := f.client.Call(context.Background(), get(t, "/first")); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, err := f.client.Call(context.Background(), get(t, "/second")); !errors.Is(err, ports.ErrAddressRefused) {
		t.Fatalf("second call: %v, want ErrAddressRefused", err)
	}
	if got := f.dialer.addresses(); len(got) != 1 {
		t.Errorf("dialed %v, want only the public address", got)
	}
	if f.resolver.calls != 2 {
		t.Errorf("resolver calls = %d, want one per connection", f.resolver.calls)
	}
}

func TestRedirectIsAFailureAndNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/start" {
				http.Redirect(w, r, "https://example.com/target", status)
			}
		})
		if _, err := f.client.Call(context.Background(), get(t, "/start")); !errors.Is(err, ports.ErrServerUnreachable) {
			t.Errorf("%d: err = %v", status, err)
		}
		if f.hits.Load() != 1 {
			t.Errorf("%d: the redirect was followed", status)
		}
	}
}

func TestStatusesAreReplies(t *testing.T) {
	for _, status := range []int{200, 201, 204, 400, 401, 403, 404, 500, 503} {
		f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		reply, err := f.client.Call(context.Background(), get(t, "/x"))
		if err != nil || reply.Status != status {
			t.Errorf("%d: %+v, %v", status, reply, err)
		}
	}
}

func TestResponseCap(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 4097)) })
	// Over the cap is its own error, still an ErrServerUnreachable for callers that do not care.
	if _, err := f.client.Call(context.Background(), get(t, "/big")); !errors.Is(err, ports.ErrReplyTooLarge) ||
		!errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("err = %v", err)
	}
	f = newFixture(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 4096)) })
	if reply, err := f.client.Call(context.Background(), get(t, "/exact")); err != nil || len(reply.Body) != 4096 {
		t.Errorf("exactly the cap: %d, %v", len(reply.Body), err)
	}
}

func TestReplyHeadersArePassedOn(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Total-Count", "42")
		w.Header().Add("X-Twice", "first")
		w.Header().Add("X-Twice", "second")
		_, _ = io.WriteString(w, "[]")
	})
	reply, err := f.client.Call(context.Background(), get(t, "/api/notes"))
	if err != nil {
		t.Fatal(err)
	}
	if reply.HeaderValue("x-total-count") != "42" || reply.HeaderValue("X-Twice") != "first" || reply.HeaderValue("X-None") != "" {
		t.Errorf("headers %v", reply.Header)
	}
}

func TestTimeout(t *testing.T) {
	f := newFixture(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	call := get(t, "/slow")
	call.Timeout = 100 * time.Millisecond
	start := time.Now()
	if _, err := f.client.Call(context.Background(), call); !errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the timeout was not honoured")
	}
}

// The call's own deadline applies, not a fixed transport limit: a server that answers after
// 3.5 s is fine for a call that allows 4.5 s (the profile's server_call_ms).
func TestTheCallDeadlineGovernsNotTheTransport(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 3.5 s")
	}
	f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(3500 * time.Millisecond)
		_, _ = io.WriteString(w, "{}")
	})
	call := get(t, "/slow")
	call.Timeout = 4500 * time.Millisecond
	if _, err := f.client.Call(context.Background(), call); err != nil {
		t.Fatalf("a 3.5 s answer within a 4.5 s call failed: %v", err)
	}
}

func TestTLSIsRequiredAndVerified(t *testing.T) {
	// A certificate for another name: refused.
	f := newFixture(t, nil)
	call := get(t, "/x")
	call.Origin = origin(t, "https://other.example.org")
	if _, err := f.client.Call(context.Background(), call); !errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("wrong certificate name: %v", err)
	}
	// Plain HTTP on the other side: the handshake fails.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") }))
	defer plain.Close()
	c, _ := New(Options{Resolver: &fakeResolver{answers: [][]netip.Addr{{publicIP}}}, Dialer: &fakeDialer{target: plain.Listener.Addr().String()}})
	if _, err := c.Call(context.Background(), get(t, "/x")); !errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("plain http: %v", err)
	}
	// The system roots do not trust the test certificate.
	sys, _ := New(Options{Resolver: f.resolver, Dialer: f.dialer})
	if _, err := sys.Call(context.Background(), get(t, "/x")); !errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("untrusted certificate: %v", err)
	}
}

func TestProxyFromTheEnvironmentIsIgnored(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	f := newFixture(t, nil)
	if _, err := f.client.Call(context.Background(), get(t, "/x")); err != nil {
		t.Errorf("a proxy from the environment was used: %v", err)
	}
}

func TestInvalidCallsNeverDial(t *testing.T) {
	f := newFixture(t, nil)
	base := get(t, "/x")
	calls := map[string]func(c *ports.ServerCall){
		"zero origin":  func(c *ports.ServerCall) { c.Origin = core.Origin{} },
		"bad path":     func(c *ports.ServerCall) { c.Path = "//evil.example.org/x" },
		"dot path":     func(c *ports.ServerCall) { c.Path = "/a/../b" },
		"method":       func(c *ports.ServerCall) { c.Method = http.MethodDelete },
		"no cap":       func(c *ports.ServerCall) { c.MaxResponseBytes = 0 },
		"header crlf":  func(c *ports.ServerCall) { c.APIKeyHeader, c.APIKey = "X-Api-Key", "a\r\nX: y" },
		"header empty": func(c *ports.ServerCall) { c.APIKeyHeader, c.APIKey = "", "k" },
	}
	for name, mod := range calls {
		c := base
		mod(&c)
		if _, err := f.client.Call(context.Background(), c); !errors.Is(err, ports.ErrServerUnreachable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if f.hits.Load() != 0 || len(f.dialer.addresses()) != 0 {
		t.Error("an invalid call reached the network")
	}
}

func TestResolverFailureIsUnreachableNotRefused(t *testing.T) {
	f := newFixture(t, nil)
	f.resolver.err = errors.New("no such host example.com")
	_, err := f.client.Call(context.Background(), get(t, "/x"))
	if !errors.Is(err, ports.ErrServerUnreachable) || errors.Is(err, ports.ErrAddressRefused) {
		t.Errorf("err = %v", err)
	}
	f.resolver.err, f.resolver.answers = nil, [][]netip.Addr{{}}
	if _, err := f.client.Call(context.Background(), get(t, "/x")); !errors.Is(err, ports.ErrServerUnreachable) {
		t.Errorf("no addresses: %v", err)
	}
}

func TestErrorsNameNothing(t *testing.T) {
	f := newFixture(t, nil, []netip.Addr{netip.MustParseAddr("10.0.0.1")})
	call := get(t, "/x")
	call.APIKeyHeader, call.APIKey = "X-Api-Key", "sk_secret"
	_, err := f.client.Call(context.Background(), call)
	for _, secret := range []string{"example.com", "sk_secret", "10.0.0.1"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q names %q", err, secret)
		}
	}
}

func TestDialRefusesWhatAnOriginNeverHolds(t *testing.T) {
	c, _ := New(Options{Resolver: &fakeResolver{answers: [][]netip.Addr{{publicIP}}}})
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "no-port", "example.com:http"} {
		if _, err := c.dial(context.Background(), "tcp", addr); !errors.Is(err, errRefused) {
			t.Errorf("dial(%q) = %v", addr, err)
		}
	}
	if _, err := New(Options{}); err == nil {
		t.Error("New without a resolver")
	}
}

type refusingDialer struct{ n int }

func (d *refusingDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	d.n++
	return nil, errors.New("connection refused 93.184.216.34")
}

func TestDialTriesEveryCheckedAddress(t *testing.T) {
	d := &refusingDialer{}
	c, _ := New(Options{Resolver: &fakeResolver{answers: [][]netip.Addr{{publicIP, netip.MustParseAddr("8.8.8.8")}}}, Dialer: d})
	_, err := c.dial(context.Background(), "tcp", "example.com:443")
	if err == nil || strings.Contains(err.Error(), "93.184") || d.n != 2 {
		t.Errorf("err = %v after %d dials", err, d.n)
	}
}
