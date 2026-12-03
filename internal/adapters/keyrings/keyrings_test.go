package keyrings

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

var (
	_ ports.Keys = (*Cache)(nil)

	instance = core.Instance{AppID: "exampleapp", SkillID: "amzn1.ask.skill.test"}
	epoch    = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

// distinctive is a 32-byte key whose text is easy to find in an error message.
const distinctive = "DISTINCTIVE-KEY-BYTES-0123456789"

// fakeSource is a ports.KeySource with a mutable key table, call counters and failure switches.
type fakeSource struct {
	mu    sync.Mutex
	keys  map[string]map[string][]byte
	err   map[string]error
	calls map[string]int
	block bool
}

func newSource() *fakeSource {
	return &fakeSource{
		keys: map[string]map[string][]byte{
			ports.KeyTypeLink:         {"k1": key('l')},
			ports.KeyTypeToken:        {"k1": key('t')},
			ports.KeyTypeClientSecret: {"s1": []byte("client-secret-0001")},
		},
		err:   map[string]error{},
		calls: map[string]int{},
	}
}

func key(b byte) []byte { return []byte(strings.Repeat(string(b), core.KeyLen)) }

func (f *fakeSource) Keys(ctx context.Context, keyType string) (map[string][]byte, error) {
	f.mu.Lock()
	f.calls[keyType]++
	block, err, keys := f.block, f.err[keyType], f.keys[keyType]
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, ports.ErrNoKeys
	}
	out := make(map[string][]byte, len(keys))
	for k, v := range keys {
		out[k] = append([]byte(nil), v...)
	}
	return out, nil
}

func (f *fakeSource) set(keyType string, keys map[string][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[keyType] = keys
}

func (f *fakeSource) fail(keyType string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err[keyType] = err
}

func (f *fakeSource) count(keyType string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[keyType]
}

func (f *fakeSource) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

var (
	skillNeed = Need{Token: true}
	linkNeed  = Need{Link: true, Token: true, ClientSecrets: true}
)

// sealKID seals an access token with the set and returns the kid in it.
func sealKID(t *testing.T, set ports.KeySet) string {
	t.Helper()
	origin, err := core.ParseOrigin("https://mower.lktec.org")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := set.Sealer.SealGrant(core.TypeAccess, core.Link{APIKey: "api", Origin: origin, UserID: "u"}, epoch.Add(24*time.Hour), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		t.Fatalf("token has %d parts", len(parts))
	}
	return parts[2]
}

func TestNeedCombinations(t *testing.T) {
	tests := []struct {
		name          string
		need          Need
		wantErr       bool
		canLink       bool
		canGrant      bool
		secrets       bool
		wantCallTypes []string
	}{
		{"skill: token only", Need{Token: true}, false, false, true, false, []string{ports.KeyTypeToken}},
		{"link only", Need{Link: true}, false, true, false, false, []string{ports.KeyTypeLink}},
		{"link function: all", linkNeed, false, true, true, true, []string{ports.KeyTypeLink, ports.KeyTypeToken, ports.KeyTypeClientSecret}},
		{"token and secrets", Need{Token: true, ClientSecrets: true}, false, false, true, true, []string{ports.KeyTypeToken, ports.KeyTypeClientSecret}},
		{"link and token", Need{Link: true, Token: true}, false, true, true, false, []string{ports.KeyTypeLink, ports.KeyTypeToken}},
		{"secrets only has no ring", Need{ClientSecrets: true}, true, false, false, false, []string{ports.KeyTypeClientSecret}},
		{"nothing", Need{}, true, false, false, false, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := newSource()
			c := New(src, instance, tc.need, &fakeClock{t: epoch}, 0, 0)
			set, err := c.KeySet(context.Background())
			if tc.wantErr {
				if !errors.Is(err, ports.ErrKeysUnavailable) {
					t.Fatalf("err = %v, want ErrKeysUnavailable", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if set.Sealer.CanLink() != tc.canLink || set.Sealer.CanGrant() != tc.canGrant {
				t.Errorf("CanLink=%v CanGrant=%v, want %v %v", set.Sealer.CanLink(), set.Sealer.CanGrant(), tc.canLink, tc.canGrant)
			}
			if (set.ClientSecrets != nil) != tc.secrets {
				t.Errorf("ClientSecrets present = %v, want %v", set.ClientSecrets != nil, tc.secrets)
			}
			if tc.secrets && !set.ClientSecrets.Verify("client-secret-0001") {
				t.Errorf("client secret from the source does not verify")
			}
			want := map[string]bool{}
			for _, k := range tc.wantCallTypes {
				want[k] = true
			}
			for _, k := range []string{ports.KeyTypeLink, ports.KeyTypeToken, ports.KeyTypeClientSecret} {
				if got := src.count(k); (got == 1) != want[k] || got > 1 {
					t.Errorf("source calls for %q = %d, want called=%v", k, got, want[k])
				}
			}
		})
	}
}

func TestDefaults(t *testing.T) {
	c := New(newSource(), instance, skillNeed, &fakeClock{t: epoch}, 0, -time.Second)
	if c.ttl != DefaultTTL || c.loadTimeout != DefaultLoadTimeout {
		t.Errorf("ttl=%v loadTimeout=%v, want defaults", c.ttl, c.loadTimeout)
	}
	c = New(newSource(), instance, skillNeed, &fakeClock{t: epoch}, time.Minute, 2*time.Second)
	if c.ttl != time.Minute || c.loadTimeout != 2*time.Second {
		t.Errorf("ttl=%v loadTimeout=%v, want the given values", c.ttl, c.loadTimeout)
	}
}

func TestCachingWithinTTL(t *testing.T) {
	src := newSource()
	clock := &fakeClock{t: epoch}
	c := New(src, instance, skillNeed, clock, time.Minute, time.Second)

	first, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute - time.Nanosecond)
	second, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Sealer != second.Sealer {
		t.Errorf("a cached call returned another sealer")
	}
	if n := src.count(ports.KeyTypeToken); n != 1 {
		t.Errorf("source calls = %d, want 1", n)
	}
}

func TestReloadAfterTTLPicksUpNewKID(t *testing.T) {
	src := newSource()
	clock := &fakeClock{t: epoch}
	c := New(src, instance, skillNeed, clock, time.Minute, time.Second)

	first, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if kid := sealKID(t, first); kid != "k1" {
		t.Fatalf("first kid = %q", kid)
	}

	src.set(ports.KeyTypeToken, map[string][]byte{"k1": key('t'), "k2": key('u')})
	clock.Advance(30 * time.Second)
	if got, _ := c.KeySet(context.Background()); sealKID(t, got) != "k1" {
		t.Errorf("a new kid showed before the TTL ran out")
	}

	clock.Advance(30 * time.Second) // exactly the TTL
	reloaded, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if kid := sealKID(t, reloaded); kid != "k2" {
		t.Errorf("kid after reload = %q, want k2", kid)
	}
	if n := src.count(ports.KeyTypeToken); n != 2 {
		t.Errorf("source calls = %d, want 2", n)
	}

	// The reload restarted the TTL.
	clock.Advance(59 * time.Second)
	if _, err := c.KeySet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := src.count(ports.KeyTypeToken); n != 2 {
		t.Errorf("source calls = %d after a cached call, want 2", n)
	}
}

func TestFailedFirstLoadIsNotCached(t *testing.T) {
	src := newSource()
	src.fail(ports.KeyTypeToken, errors.New("store down"))
	c := New(src, instance, skillNeed, &fakeClock{t: epoch}, time.Hour, time.Second)

	for i := 1; i <= 2; i++ {
		_, err := c.KeySet(context.Background())
		if !errors.Is(err, ports.ErrKeysUnavailable) {
			t.Fatalf("attempt %d: err = %v, want ErrKeysUnavailable", i, err)
		}
		if n := src.count(ports.KeyTypeToken); n != i {
			t.Fatalf("attempt %d: source calls = %d; a failure must not be cached", i, n)
		}
	}

	src.fail(ports.KeyTypeToken, nil)
	set, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatalf("after recovery: %v", err)
	}
	if !set.Sealer.CanGrant() {
		t.Errorf("recovered set cannot grant")
	}
}

func TestNoKeysIsKeysUnavailable(t *testing.T) {
	src := newSource()
	src.set(ports.KeyTypeToken, nil)
	_, err := New(src, instance, skillNeed, &fakeClock{t: epoch}, 0, 0).KeySet(context.Background())
	if !errors.Is(err, ports.ErrKeysUnavailable) {
		t.Errorf("err = %v, want ErrKeysUnavailable", err)
	}
}

func TestFailedReloadKeepsServingTheOldSet(t *testing.T) {
	src := newSource()
	clock := &fakeClock{t: epoch}
	c := New(src, instance, skillNeed, clock, time.Minute, time.Second)

	first, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	src.fail(ports.KeyTypeToken, errors.New("store down"))
	clock.Advance(2 * time.Minute)
	for i := 0; i < 2; i++ {
		got, err := c.KeySet(context.Background())
		if err != nil {
			t.Fatalf("call %d: err = %v, want the old set", i, err)
		}
		if got.Sealer != first.Sealer {
			t.Errorf("call %d: another sealer than the old one", i)
		}
	}
	if n := src.count(ports.KeyTypeToken); n != 2 {
		t.Errorf("source calls = %d, want 2 (one load, one failed reload, then a wait of RetryAfter)", n)
	}

	// The store comes back with a new kid: the first request after RetryAfter picks it up.
	src.fail(ports.KeyTypeToken, nil)
	src.set(ports.KeyTypeToken, map[string][]byte{"k1": key('t'), "k2": key('u')})
	if got, _ := c.KeySet(context.Background()); got.Sealer != first.Sealer {
		t.Error("reloaded before RetryAfter")
	}
	clock.Advance(RetryAfter)
	got, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if kid := sealKID(t, got); kid != "k2" {
		t.Errorf("kid after recovery = %q, want k2", kid)
	}
}

func TestFailedReloadWithInvalidKeysKeepsTheOldSet(t *testing.T) {
	src := newSource()
	clock := &fakeClock{t: epoch}
	c := New(src, instance, skillNeed, clock, time.Minute, time.Second)
	first, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	src.set(ports.KeyTypeToken, map[string][]byte{"k1": []byte(distinctive[:10])})
	clock.Advance(time.Hour)
	got, err := c.KeySet(context.Background())
	if err != nil || got.Sealer != first.Sealer {
		t.Errorf("err = %v, same sealer = %v", err, got.Sealer == first.Sealer)
	}
}

func TestPartialFailureCachesNothing(t *testing.T) {
	src := newSource()
	src.fail(ports.KeyTypeClientSecret, errors.New("store down"))
	clock := &fakeClock{t: epoch}
	c := New(src, instance, linkNeed, clock, time.Hour, time.Second)

	if _, err := c.KeySet(context.Background()); !errors.Is(err, ports.ErrKeysUnavailable) {
		t.Fatalf("err = %v, want ErrKeysUnavailable", err)
	}
	src.fail(ports.KeyTypeClientSecret, nil)
	set, err := c.KeySet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !set.Sealer.CanLink() || !set.Sealer.CanGrant() || set.ClientSecrets == nil {
		t.Errorf("incomplete set after recovery: %+v", set)
	}
}

func TestInvalidKeys(t *testing.T) {
	tests := []struct {
		name    string
		need    Need
		keyType string
		keys    map[string][]byte
		leaks   []string
	}{
		{"token key too short", skillNeed, ports.KeyTypeToken, map[string][]byte{"k1": []byte(distinctive[:31])}, []string{distinctive[:31]}},
		{"token key too long", skillNeed, ports.KeyTypeToken, map[string][]byte{"k1": []byte(distinctive + "X")}, []string{distinctive}},
		{"link key too short", Need{Link: true}, ports.KeyTypeLink, map[string][]byte{"k1": []byte(distinctive[:16])}, []string{distinctive[:16]}},
		{"empty key", skillNeed, ports.KeyTypeToken, map[string][]byte{"k1": {}}, nil},
		{"kid with a dot", skillNeed, ports.KeyTypeToken, map[string][]byte{"a.b": []byte(distinctive)}, []string{distinctive}},
		{"kid too long", skillNeed, ports.KeyTypeToken, map[string][]byte{strings.Repeat("k", 17): []byte(distinctive)}, []string{distinctive}},
		{"empty kid", skillNeed, ports.KeyTypeToken, map[string][]byte{"": []byte(distinctive)}, []string{distinctive}},
		{"date-like kid that is no date", skillNeed, ports.KeyTypeToken, map[string][]byte{"20261340-1": []byte(distinctive)}, []string{distinctive}},
		{"one bad key among good ones", skillNeed, ports.KeyTypeToken, map[string][]byte{"k1": key('t'), "k2": []byte(distinctive[:5])}, []string{distinctive[:5]}},
		{"client secret too short", Need{Token: true, ClientSecrets: true}, ports.KeyTypeClientSecret, map[string][]byte{"s1": []byte("SHORTSECRET")}, []string{"SHORTSECRET"}},
		{"client secret not printable", Need{Token: true, ClientSecrets: true}, ports.KeyTypeClientSecret, map[string][]byte{"s1": []byte("not-printable-\x01\x02\x03")}, []string{"not-printable"}},
		{"client secret kid invalid", Need{Token: true, ClientSecrets: true}, ports.KeyTypeClientSecret, map[string][]byte{"bad kid": []byte("SECRET-0123456789ABCDEF")}, []string{"SECRET-0123456789ABCDEF"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := newSource()
			src.set(tc.keyType, tc.keys)
			c := New(src, instance, tc.need, &fakeClock{t: epoch}, 0, 0)
			_, err := c.KeySet(context.Background())
			if !errors.Is(err, ports.ErrKeysUnavailable) {
				t.Fatalf("err = %v, want ErrKeysUnavailable", err)
			}
			if !errors.Is(err, core.ErrKeyRing) {
				t.Errorf("err = %v does not wrap core.ErrKeyRing", err)
			}
			for _, leak := range tc.leaks {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error leaks key material %q: %v", leak, err)
				}
			}
		})
	}
}

func TestInvalidInstance(t *testing.T) {
	bad := core.Instance{AppID: "Bad App!", SkillID: "x"}
	_, err := New(newSource(), bad, skillNeed, &fakeClock{t: epoch}, 0, 0).KeySet(context.Background())
	if !errors.Is(err, ports.ErrKeysUnavailable) {
		t.Errorf("err = %v, want ErrKeysUnavailable", err)
	}
}

func TestSourceErrorsNeverCarryKeyBytes(t *testing.T) {
	src := newSource()
	src.set(ports.KeyTypeToken, map[string][]byte{"k1": []byte(distinctive)})
	src.fail(ports.KeyTypeToken, fmt.Errorf("backend echoed %s", distinctive))
	_, err := New(src, instance, skillNeed, &fakeClock{t: epoch}, 0, 0).KeySet(context.Background())
	if !errors.Is(err, ports.ErrKeysUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), distinctive) {
		t.Errorf("the source's error text reached the caller: %v", err)
	}
}

func TestLoadTimeoutIsHonoured(t *testing.T) {
	src := newSource()
	src.block = true
	c := New(src, instance, skillNeed, &fakeClock{t: epoch}, time.Minute, 20*time.Millisecond)

	done := make(chan error, 1)
	go func() {
		_, err := c.KeySet(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ports.ErrKeysUnavailable) {
			t.Errorf("err = %v, want ErrKeysUnavailable", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("KeySet did not return after the load timeout")
	}
}

// deadlineSource records how much time each call was given.
type deadlineSource struct {
	*fakeSource
	mu    sync.Mutex
	given []time.Duration
}

func (d *deadlineSource) Keys(ctx context.Context, keyType string) (map[string][]byte, error) {
	if dl, ok := ctx.Deadline(); ok {
		d.mu.Lock()
		d.given = append(d.given, time.Until(dl))
		d.mu.Unlock()
	}
	return d.fakeSource.Keys(ctx, keyType)
}

func (d *deadlineSource) last() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.given[len(d.given)-1]
}

// The first load of a fresh instance has nothing to fall back on and gets FirstLoadTimeout; a
// reload while a set is held keeps the short configured bound.
func TestFirstLoadGetsTheLongerTimeout(t *testing.T) {
	src := &deadlineSource{fakeSource: newSource()}
	clock := &fakeClock{t: epoch}
	c := New(src, instance, skillNeed, clock, time.Minute, time.Second)

	if _, err := c.KeySet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := src.last(); got <= 2*time.Second || got > FirstLoadTimeout {
		t.Errorf("first load was given %v, want about %v", got, FirstLoadTimeout)
	}

	clock.Advance(2 * time.Minute)
	if _, err := c.KeySet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := src.last(); got > time.Second {
		t.Errorf("reload was given %v, want at most the configured 1s", got)
	}
}

func TestALongerConfiguredTimeoutWinsForTheFirstLoad(t *testing.T) {
	src := &deadlineSource{fakeSource: newSource()}
	c := New(src, instance, skillNeed, &fakeClock{t: epoch}, time.Minute, 10*time.Second)
	if _, err := c.KeySet(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := src.last(); got <= FirstLoadTimeout {
		t.Errorf("first load was given %v, want the configured 10s", got)
	}
}

func TestCallerContextCancelStopsTheLoad(t *testing.T) {
	src := newSource()
	src.block = true
	c := New(src, instance, skillNeed, &fakeClock{t: epoch}, time.Minute, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() {
		_, err := c.KeySet(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ports.ErrKeysUnavailable) {
			t.Errorf("err = %v, want ErrKeysUnavailable", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("KeySet ignored the cancelled context")
	}
}

func TestConcurrentCallsLoadOnce(t *testing.T) {
	src := newSource()
	c := New(src, instance, linkNeed, &fakeClock{t: epoch}, time.Hour, time.Second)

	const workers = 16
	var wg sync.WaitGroup
	sealers := make([]*core.Sealer, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set, err := c.KeySet(context.Background())
			sealers[i], errs[i] = set.Sealer, err
		}()
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if sealers[i] != sealers[0] {
			t.Errorf("worker %d got another sealer", i)
		}
	}
	if n := src.total(); n != 3 {
		t.Errorf("source calls = %d, want 3 (one per key type)", n)
	}
}
