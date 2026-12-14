package bom

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// errorTTL is how long a failed fetch is remembered, so that a page full
	// of images does not hammer a server that is down.
	errorTTL = 15 * time.Second
	// staleLimit is how long past its expiry a value may still be served
	// when refreshing it fails or is slow.
	staleLimit = 30 * time.Minute
	// patience is how long a refresh may take before callers are given the
	// old value instead.
	patience = 3 * time.Second
	// waitLimit is how long a caller waits when there is no old value. One
	// request may wait twice, for a list and then for an image on it, and
	// proxies tend to give up after a minute.
	waitLimit = 25 * time.Second
)

var errSlow = errors.New("its server is taking too long to answer")

// cache holds fetched values. Concurrent requests for one key share a fetch.
type cache struct {
	mu      sync.Mutex
	entries map[string]*entry
}

// entry is one fetch. The second group of fields is written before ready is
// closed and not after.
type entry struct {
	ready   chan struct{}
	started time.Time
	old     *result // from before this fetch, or nil

	result  *result // the old one if the fetch failed, so possibly nil
	err     error
	expires time.Time // when to fetch again
}

type result struct {
	value   any
	expired time.Time
}

func (r *result) usable() bool { return r != nil && time.Since(r.expired) < staleLimit }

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
		next := &entry{ready: make(chan struct{}), started: time.Now()}
		if e != nil && e.result.usable() {
			next.old = e.result
		}
		e = next
		c.entries[key] = e
		go func() {
			defer close(e.ready)
			v, err := fetch()
			if err != nil {
				e.result, e.err, e.expires = e.old, err, time.Now().Add(errorTTL)
				return
			}
			e.expires = e.started.Add(ttl)
			e.result = &result{v, e.expires}
		}()
	}
	c.mu.Unlock()

	var zero T
	if !e.done() {
		ctx, cancel := context.WithTimeoutCause(ctx, waitLimit, errSlow)
		defer cancel()
		var late <-chan time.Time
		if e.old.usable() {
			late = time.After(time.Until(e.started.Add(patience)))
		}
		select {
		case <-e.ready:
		case <-late:
			return e.old.value.(T), nil
		case <-ctx.Done():
			return zero, context.Cause(ctx)
		}
	}
	if e.err != nil && !e.result.usable() {
		return zero, e.err
	}
	return e.result.value.(T), nil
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
