package rpt

import (
	"context"
	"errors"
	"sync"
	"time"
)

// payload is a complete workbook with its validators. It is shared and must not be
// modified.
type payload struct {
	body         []byte
	lastModified string // raw header, "" when absent or invalid
	etag         string
	fetchedAt    time.Time
	validatedAt  time.Time
}

type cacheEntry struct {
	payload
	expiresAt time.Time
	lastUsed  time.Time
}

type inflightCall struct {
	done      chan struct{}
	payload   payload
	err       error
	abandoned bool
}

// loadFunc loads a body. stale is the expired copy to revalidate, or nil.
type loadFunc func(ctx context.Context, stale *payload) (payload, error)

// bodyCache is an in-memory read-through cache with singleflight coalescing. It never
// stores errors, and waiters retry when the request owner was canceled or had too little
// time left. An expired body is never served, but it stays available for revalidation until
// it is evicted.
type bodyCache struct {
	ttl      time.Duration
	maxItems int
	maxBytes int
	now      func() time.Time

	mu         sync.Mutex
	totalBytes int
	entries    map[string]*cacheEntry
	inflight   map[string]*inflightCall
}

func newBodyCache(ttl time.Duration, maxItems, maxBytes int, now func() time.Time) *bodyCache {
	return &bodyCache{
		ttl: ttl, maxItems: maxItems, maxBytes: maxBytes, now: now,
		entries:  make(map[string]*cacheEntry),
		inflight: make(map[string]*inflightCall),
	}
}

// get returns the cached payload for key or loads it once for all concurrent callers.
// load must validate the body: whatever it returns without an error is cached.
func (c *bodyCache) get(ctx context.Context, key string, load loadFunc) (p payload, cached bool, err error) {
	for {
		if err := ctx.Err(); err != nil {
			return payload{}, false, err
		}
		c.mu.Lock()
		var stale *payload
		if e, ok := c.entries[key]; ok {
			now := c.now()
			if now.Before(e.expiresAt) {
				e.lastUsed = now
				c.mu.Unlock()
				return e.payload, true, nil
			}
			copied := e.payload
			stale = &copied
		}
		if call, busy := c.inflight[key]; busy {
			c.mu.Unlock()
			select {
			case <-call.done:
				if call.abandoned {
					continue
				}
				return call.payload, false, call.err
			case <-ctx.Done():
				return payload{}, false, ctx.Err()
			}
		}
		call := &inflightCall{done: make(chan struct{}), abandoned: true}
		c.inflight[key] = call
		c.mu.Unlock()
		return c.lead(ctx, key, stale, call, load)
	}
}

// lead runs load as the owner. The deferred release also covers a panic in load, in
// which case the call stays abandoned and waiters load the body themselves.
func (c *bodyCache) lead(ctx context.Context, key string, stale *payload, call *inflightCall, load loadFunc) (payload, bool, error) {
	defer func() {
		c.mu.Lock()
		delete(c.inflight, key)
		if !call.abandoned && call.err == nil {
			c.putLocked(key, call.payload)
		}
		c.mu.Unlock()
		close(call.done)
	}()
	p, err := load(ctx, stale)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return payload{}, false, ctxErr
	}
	var local *localDeadlineError
	if errors.As(err, &local) {
		return payload{}, false, err // the call stays abandoned
	}
	call.payload, call.err, call.abandoned = p, err, false
	return p, false, err
}

func (c *bodyCache) removeLocked(key string) {
	if e, ok := c.entries[key]; ok {
		c.totalBytes -= len(e.body)
		delete(c.entries, key)
	}
}

func (c *bodyCache) putLocked(key string, p payload) {
	c.removeLocked(key)
	if len(p.body) > c.maxBytes || c.maxItems < 1 {
		return
	}
	for len(c.entries) >= c.maxItems || c.totalBytes+len(p.body) > c.maxBytes {
		oldest := ""
		for k, e := range c.entries {
			if oldest == "" || e.lastUsed.Before(c.entries[oldest].lastUsed) {
				oldest = k
			}
		}
		c.removeLocked(oldest)
	}
	now := c.now()
	c.entries[key] = &cacheEntry{payload: p, expiresAt: now.Add(c.ttl), lastUsed: now}
	c.totalBytes += len(p.body)
}
