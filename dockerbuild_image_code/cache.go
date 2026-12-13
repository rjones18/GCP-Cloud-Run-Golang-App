package main

import (
	"sync"
	"time"
)

// TTLCache is a small in-memory cache with per-entry expiry and a size cap. Cloud Run
// instances are short-lived, so this just absorbs repeat lookups within one instance.
type TTLCache[V any] struct {
	mu      sync.Mutex
	items   map[string]cacheEntry[V]
	maxSize int
	now     func() time.Time // overridable in tests
}

type cacheEntry[V any] struct {
	value   V
	expires time.Time
}

func NewTTLCache[V any](maxSize int) *TTLCache[V] {
	return &TTLCache[V]{items: map[string]cacheEntry[V]{}, maxSize: maxSize, now: time.Now}
}

func (c *TTLCache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || c.now().After(e.expires) {
		delete(c.items, key)
		var zero V
		return zero, false
	}
	return e.value, true
}

func (c *TTLCache[V]) Set(key string, value V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.maxSize {
		c.evictLocked()
	}
	c.items[key] = cacheEntry[V]{value: value, expires: c.now().Add(ttl)}
}

// evictLocked drops expired entries, then arbitrary ones until there's room.
func (c *TTLCache[V]) evictLocked() {
	now := c.now()
	for k, e := range c.items {
		if now.After(e.expires) {
			delete(c.items, k)
		}
	}
	for k := range c.items {
		if len(c.items) < c.maxSize {
			break
		}
		delete(c.items, k)
	}
}

func (c *TTLCache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

// RateLimiter allows `limit` events per key in each fixed window.
type RateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	counts  map[string]int
	started time.Time
	now     func() time.Time
}

func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{limit: limit, window: window, counts: map[string]int{}, now: time.Now}
}

func (r *RateLimiter) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if now.Sub(r.started) >= r.window {
		r.started = now
		clear(r.counts)
	}
	if r.counts[key] >= r.limit {
		return false
	}
	r.counts[key]++
	return true
}
