package bom

import (
	"context"
	"sync"
	"time"
)

const (
	// errorTTL is how long a failed fetch is remembered, so that a page full
	// of images does not hammer a server that is down.
	errorTTL = 15 * time.Second
	// staleLimit is how long past its expiry a value may still be served
	// when refreshing it fails.
	staleLimit = 30 * time.Minute
)

// cache holds fetched values. Concurrent requests for one key share a fetch.
type cache struct {
	mu      sync.Mutex
	entries map[string]*entry
}

// entry's other fields are written before ready is closed and not after.
type entry struct {
	ready   chan struct{}
	value   any
	err     error
	expires time.Time
	fresh   time.Time // when value stopped being fresh, for staleLimit
}

func (e *entry) done() bool {
	select {
	case <-e.ready:
		return true
	default:
		return false
	}
}

// cached returns the value for key, calling fetch if it is missing or expired.
// The fetch outlives ctx: other callers may be waiting for it too.
func cached[T any](ctx context.Context, c *cache, key string, ttl time.Duration, fetch func() (T, error)) (T, error) {
	c.mu.Lock()
	e := c.entries[key]
	if e == nil || (e.done() && time.Now().After(e.expires)) {
		old := e
		e = &entry{ready: make(chan struct{})}
		c.entries[key] = e
		go func() {
			defer close(e.ready)
			now := time.Now()
			if v, err := fetch(); err == nil {
				e.value, e.expires = v, now.Add(ttl)
				e.fresh = e.expires
			} else if old != nil && old.err == nil && now.Sub(old.fresh) < staleLimit {
				e.value, e.fresh, e.expires = old.value, old.fresh, now.Add(errorTTL)
			} else {
				e.err, e.expires = err, time.Now().Add(errorTTL)
			}
		}()
	}
	c.mu.Unlock()

	var zero T
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-e.ready:
	}
	if e.err != nil {
		return zero, e.err
	}
	return e.value.(T), nil
}

// has reports whether there is a value for key, or one is on its way.
func (c *cache) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key] != nil
}

// sweep forgets entries too old to be served even as stale values.
func (c *cache) sweep() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if e.done() && time.Since(e.expires) > staleLimit {
			delete(c.entries, k)
		}
	}
}
