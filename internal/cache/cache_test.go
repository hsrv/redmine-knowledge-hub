package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLCacheExpiration(t *testing.T) {
	c := New[string](30 * time.Millisecond)
	c.Set("hello")
	if v, ok := c.Get(); !ok || v != "hello" {
		t.Fatalf("expected cached value, got %q ok=%v", v, ok)
	}
	time.Sleep(50 * time.Millisecond)
	if _, ok := c.Get(); ok {
		t.Fatal("expected cache entry to expire")
	}
}

func TestTTLCacheSingleflightDeduplication(t *testing.T) {
	c := New[int](time.Minute)
	var calls int32
	gate := make(chan struct{})

	var wg sync.WaitGroup
	results := make([]int, 8)
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := c.GetOrFetch(context.Background(), func(ctx context.Context) (int, error) {
				atomic.AddInt32(&calls, 1)
				<-gate
				return 42, nil
			})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			results[i] = v
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected singleflight to invoke fetchFn once, got %d", got)
	}
	for i, v := range results {
		if v != 42 {
			t.Fatalf("results[%d]=%d, want 42", i, v)
		}
	}
}

func TestTTLCacheGenerationPreventsStaleOverwrite(t *testing.T) {
	c := New[string](time.Minute)
	gen := c.Generation()
	c.Invalidate()
	if c.SetIfGeneration("stale", gen) {
		t.Fatal("SetIfGeneration should reject outdated generation after Invalidate")
	}
	if _, ok := c.Get(); ok {
		t.Fatal("cache should remain empty after rejected stale write")
	}
}

func TestTTLCacheSWRReturnsStaleImmediatelyAndRevalidates(t *testing.T) {
	c := New[string](120 * time.Millisecond)
	c.Set("v1")
	time.Sleep(150 * time.Millisecond)

	var calls int32
	v, err := c.GetOrFetchSWR(context.Background(), time.Second, func(ctx context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(15 * time.Millisecond)
		return "v2", nil
	})
	if err != nil || v != "v1" {
		t.Fatalf("expected immediate stale v1, got %q err=%v", v, err)
	}
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected 1 background refresh, got %d", atomic.LoadInt32(&calls))
	}
	if fresh, ok := c.Get(); !ok || fresh != "v2" {
		t.Fatalf("expected refreshed v2 in cache, got %q ok=%v", fresh, ok)
	}
}
