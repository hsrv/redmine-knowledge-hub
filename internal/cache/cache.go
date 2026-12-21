package cache

import (
	"context"
	"sync"
	"time"
)

type inflightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// TTLCache holds a single cached value with expiration, singleflight deduplication,
// and generation tracking to prevent stale fetches from overwriting newer invalidations.
type TTLCache[T any] struct {
	mu         sync.RWMutex
	value      T
	hasValue   bool
	expiresAt  time.Time
	ttl        time.Duration
	generation uint64

	fetchMu  sync.Mutex
	inflight *inflightCall[T]
}

func New[T any](ttl time.Duration) *TTLCache[T] {
	return &TTLCache[T]{ttl: ttl}
}

func (c *TTLCache[T]) Get() (T, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.hasValue || time.Now().After(c.expiresAt) {
		var zero T
		return zero, false
	}
	return c.value, true
}

func (c *TTLCache[T]) Set(v T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.value = v
	c.hasValue = true
	c.expiresAt = time.Now().Add(c.ttl)
}

func (c *TTLCache[T]) SetIfGeneration(v T, gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != gen {
		return false
	}
	c.value = v
	c.hasValue = true
	c.expiresAt = time.Now().Add(c.ttl)
	return true
}

func (c *TTLCache[T]) Generation() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.generation
}

func (c *TTLCache[T]) Invalidate() {
	c.mu.Lock()
	c.generation++
	var zero T
	c.value = zero
	c.hasValue = false
	c.expiresAt = time.Time{}
	c.mu.Unlock()

	c.fetchMu.Lock()
	c.inflight = nil
	c.fetchMu.Unlock()
}

func (c *TTLCache[T]) GetOrFetch(ctx context.Context, fetchFn func(context.Context) (T, error)) (T, error) {
	if v, ok := c.Get(); ok {
		return v, nil
	}

	c.fetchMu.Lock()
	if v, ok := c.Get(); ok {
		c.fetchMu.Unlock()
		return v, nil
	}
	if call := c.inflight; call != nil {
		c.fetchMu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}

	gen := c.Generation()
	call := &inflightCall[T]{done: make(chan struct{})}
	c.inflight = call
	c.fetchMu.Unlock()

	val, err := fetchFn(ctx)
	call.val = val
	call.err = err
	if err == nil {
		c.SetIfGeneration(val, gen)
	}

	c.fetchMu.Lock()
	if c.inflight == call {
		c.inflight = nil
	}
	c.fetchMu.Unlock()
	close(call.done)

	return val, err
}

// GetOrFetchSWR implements Stale-While-Revalidate:
// - If fresh: returns immediately.
// - If expired but within staleWindow: returns the stale value immediately AND refreshes in the background (singleflight).
// - Otherwise: performs a normal blocking GetOrFetch.
func (c *TTLCache[T]) GetOrFetchSWR(ctx context.Context, staleWindow time.Duration, fetchFn func(context.Context) (T, error)) (T, error) {
	now := time.Now()
	c.mu.RLock()
	has := c.hasValue
	val := c.value
	exp := c.expiresAt
	c.mu.RUnlock()

	if has && !now.After(exp) {
		return val, nil
	}
	if has && staleWindow > 0 && !now.After(exp.Add(staleWindow)) {
		c.fetchMu.Lock()
		if c.inflight == nil {
			gen := c.Generation()
			call := &inflightCall[T]{done: make(chan struct{})}
			c.inflight = call
			c.fetchMu.Unlock()
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				freshVal, err := fetchFn(bgCtx)
				call.val = freshVal
				call.err = err
				if err == nil {
					c.SetIfGeneration(freshVal, gen)
				}
				c.fetchMu.Lock()
				if c.inflight == call {
					c.inflight = nil
				}
				c.fetchMu.Unlock()
				close(call.done)
			}()
		} else {
			c.fetchMu.Unlock()
		}
		return val, nil
	}
	return c.GetOrFetch(ctx, fetchFn)
}
