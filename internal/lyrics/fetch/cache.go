package fetch

import (
	"errors"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
)

// CacheState is the per-signature result state held in the session cache.
type CacheState int

const (
	// CacheFound holds fetched lyrics.
	CacheFound CacheState = iota
	// CacheNotFound is a negative cache entry (track has no lyrics).
	CacheNotFound
	// CacheRateLimited mirrors the provider cooldown for quick lookups;
	// the authoritative check is rateLimit.Blocked (see ratelimit.go).
	CacheRateLimited
	// CachePending marks an in-flight request so concurrent lookups skip.
	CachePending
)

type cacheEntry struct {
	pending          *Pending
	state            CacheState
	data             *lyrics.Data
	at               time.Time
	rateLimitedUntil time.Time
}

// Cache is a session-scoped, per-signature lyrics cache.
type Cache struct {
	mu    sync.Mutex
	items map[string]cacheEntry
}

// NewCache returns an empty cache.
func NewCache() *Cache { return &Cache{items: make(map[string]cacheEntry)} }

// Lookup returns the state for sig. An expired rate-limited entry is treated
// as a miss so the track can be retried.
func (c *Cache) Lookup(sig string) (CacheState, *lyrics.Data, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[sig]
	if !ok {
		return 0, nil, false
	}
	if e.state == CacheRateLimited && time.Now().After(e.rateLimitedUntil) {
		delete(c.items, sig)
		return 0, nil, false
	}
	return e.state, e.data, true
}

// Store records a result for sig.
func (c *Cache) Store(sig string, state CacheState, data *lyrics.Data) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[sig] = cacheEntry{state: state, data: data, at: time.Now()}
}

// StoreRateLimited records a cooldown mirror for sig.
func (c *Cache) StoreRateLimited(sig string, retryAfter time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[sig] = cacheEntry{
		state:            CacheRateLimited,
		at:               time.Now(),
		rateLimitedUntil: time.Now().Add(retryAfter),
	}
}

// Clear removes sig, allowing a manual re-fetch to bypass negative entries.
func (c *Cache) Clear(sig string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, sig)
}

// Pending binds an in-flight lookup to its session and track generation.
type Pending struct {
	cache      *Cache
	sig        string
	generation int
}

// Begin reserves a missing entry atomically. A new generation can supersede
// old pending work on the same track without losing previous successes.
func (c *Cache) Begin(sig string, generation int, force bool) *Pending {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[sig]; ok && !force && (e.pending == nil || e.pending.generation == generation) {
		return nil
	}
	p := &Pending{cache: c, sig: sig, generation: generation}
	c.items[sig] = cacheEntry{state: CachePending, pending: p}
	return p
}

// CancelPending releases a reservation without dropping completed hits.
func (c *Cache) CancelPending(sig string, generation int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p := c.items[sig].pending; p != nil && p.generation == generation {
		delete(c.items, sig)
	}
}

// Finish publishes only if this reservation still owns the cache entry.
func (p *Pending) Finish(data *lyrics.Data, err error) {
	c := p.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items[p.sig].pending != p {
		return
	}
	switch {
	case err == nil && data != nil:
		c.items[p.sig] = cacheEntry{state: CacheFound, data: data}
	case errors.Is(err, ErrNotFound) || errors.Is(err, ErrNoMatch):
		c.items[p.sig] = cacheEntry{state: CacheNotFound}
	default:
		delete(c.items, p.sig)
	}
}
