// Package keyrings implements ports.Keys on top of a ports.KeySource: it reads the key types a
// function may read, builds the core's rings and sealer, caches them, and reloads them after a
// while so that a new kid is picked up without a restart (ADR 0001, section 11). A failed load
// is not cached: the next request tries again.
package keyrings

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Defaults of a cache.
const (
	// DefaultTTL is how long a loaded key set is used before it is read again.
	DefaultTTL = 5 * time.Minute
	// DefaultLoadTimeout bounds a reload while a key set is held (ADR 0001, section 6: one key source
	// call, 1 s). A reload that fails keeps the old set, so a short bound costs nothing.
	DefaultLoadTimeout = time.Second
	// FirstLoadTimeout bounds the first load of a fresh instance, which has no set to fall back on.
	// On a cold function the first call to the store pays the TLS handshake, the signature and the
	// decryption on a small CPU share; 1 s proved too short (the first voice request after idle
	// answered "unavailable"). A longer configured load timeout wins.
	FirstLoadTimeout = 4 * time.Second
	// RetryAfter is how long a cache that holds a key set waits after a failed reload.
	RetryAfter = 30 * time.Second
)

// Need says which key types a function reads (ADR 0001, section 4: the skill function reads
// the token key only).
type Need struct {
	Link          bool
	Token         bool
	ClientSecrets bool
}

// Cache is a ports.Keys. It is safe for concurrent use.
type Cache struct {
	source      ports.KeySource
	instance    core.Instance
	need        Need
	clock       ports.Clock
	ttl         time.Duration
	loadTimeout time.Duration

	mu       sync.Mutex
	set      ports.KeySet
	loadedAt time.Time
	loaded   bool
}

// New builds a cache. ttl and loadTimeout of zero take the defaults.
func New(source ports.KeySource, instance core.Instance, need Need, clock ports.Clock, ttl, loadTimeout time.Duration) *Cache {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if loadTimeout <= 0 {
		loadTimeout = DefaultLoadTimeout
	}
	return &Cache{source: source, instance: instance, need: need, clock: clock, ttl: ttl, loadTimeout: loadTimeout}
}

// KeySet implements ports.Keys.
func (c *Cache) KeySet(ctx context.Context) (ports.KeySet, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock.Now()
	if c.loaded && now.Sub(c.loadedAt) < c.ttl {
		return c.set, nil
	}
	timeout := c.loadTimeout
	if !c.loaded {
		timeout = max(timeout, FirstLoadTimeout)
	}
	set, err := c.load(ctx, timeout)
	if err != nil {
		if c.loaded {
			// The old set still opens every token it opened before; a store hiccup must not
			// take the function down until the next successful load. The next attempt waits
			// RetryAfter, so an outage of the store does not cost every request a load timeout.
			if retry := min(RetryAfter, c.ttl); retry > 0 {
				c.loadedAt = now.Add(retry - c.ttl)
			}
			return c.set, nil
		}
		return ports.KeySet{}, err
	}
	c.set, c.loadedAt, c.loaded = set, now, true
	return set, nil
}

func (c *Cache) load(ctx context.Context, timeout time.Duration) (ports.KeySet, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var link, token *core.KeyRing
	var set ports.KeySet
	ring := func(keyType string, purpose core.Purpose) (*core.KeyRing, error) {
		keys, err := c.source.Keys(ctx, keyType)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", ports.ErrKeysUnavailable, keyType)
		}
		r, err := core.NewKeyRing(purpose, keys)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ports.ErrKeysUnavailable, keyType, err)
		}
		return r, nil
	}
	var err error
	if c.need.Link {
		if link, err = ring(ports.KeyTypeLink, core.PurposeLink); err != nil {
			return ports.KeySet{}, err
		}
	}
	if c.need.Token {
		if token, err = ring(ports.KeyTypeToken, core.PurposeToken); err != nil {
			return ports.KeySet{}, err
		}
	}
	if c.need.ClientSecrets {
		secrets, err := c.source.Keys(ctx, ports.KeyTypeClientSecret)
		if err != nil {
			return ports.KeySet{}, fmt.Errorf("%w: %s", ports.ErrKeysUnavailable, ports.KeyTypeClientSecret)
		}
		if set.ClientSecrets, err = core.NewClientSecrets(secrets); err != nil {
			return ports.KeySet{}, fmt.Errorf("%w: %s: %w", ports.ErrKeysUnavailable, ports.KeyTypeClientSecret, err)
		}
	}
	if set.Sealer, err = core.NewSealer(c.instance, link, token); err != nil {
		return ports.KeySet{}, fmt.Errorf("%w: %w", ports.ErrKeysUnavailable, err)
	}
	return set, nil
}
