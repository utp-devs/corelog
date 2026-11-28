// Package cachetest is the language-neutral conformance suite for caching
// adapters that store entries. Run calls a factory that returns a fresh, empty
// cache for each scenario; the factory must configure a negative TTL of at least
// one second, because scenario 6 depends on it. Adapters that store nothing
// (the noop driver) are not expected to pass the suite.
//
// Scenarios, in the order Run executes them:
//
//  1. SetGetDelete: a stored value is returned as a copy; a missing key returns
//     cache.ErrMiss; Delete removes the entry and deleting a missing key is not an error.
//  2. ExpiresAfterTTL: an entry with a 100 ms TTL misses after it expires.
//  3. GetOrLoadLoadsOnce: the second GetOrLoad for a key returns the stored value
//     without calling the loader.
//  4. SingleFlight: 50 concurrent GetOrLoad calls on a missing key call the loader
//     once and all receive its value.
//  5. NegativeCaching: a loader returning cache.ErrNotFound is called once; both
//     calls return cache.ErrNotFound.
//  6. LoadErrorNotCached: a loader error (not ErrNotFound) is returned, and the next
//     call calls the loader again.
//  7. InvalidateTag: after Invalidate(namespace, name), entries stored with that tag
//     miss and reload; an entry stored without the tag still hits.
//  8. RejectsNonPositiveTTL: Set and GetOrLoad with a zero TTL return an error.
//  9. CloseIsIdempotent: Close returns nil twice.
package cachetest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
)

// Run executes every scenario, each against a fresh cache from factory.
func Run(t *testing.T, factory func(t *testing.T) cache.Cache) {
	t.Helper()
	scenarios := []struct {
		name string
		fn   func(t *testing.T, c cache.Cache)
	}{
		{"SetGetDelete", setGetDelete},
		{"ExpiresAfterTTL", expiresAfterTTL},
		{"GetOrLoadLoadsOnce", getOrLoadLoadsOnce},
		{"SingleFlight", singleFlight},
		{"NegativeCaching", negativeCaching},
		{"LoadErrorNotCached", loadErrorNotCached},
		{"InvalidateTag", invalidateTag},
		{"RejectsNonPositiveTTL", rejectsNonPositiveTTL},
		{"CloseIsIdempotent", closeIsIdempotent},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			sc.fn(t, factory(t))
		})
	}
}

const ttl = time.Minute

func setGetDelete(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	if _, err := c.Get(ctx, "k"); !errors.Is(err, cache.ErrMiss) {
		t.Fatalf("get missing = %v, want ErrMiss", err)
	}
	if err := c.Set(ctx, "k", []byte("v"), ttl); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := c.Get(ctx, "k")
	if err != nil || string(got) != "v" {
		t.Fatalf("get = %q, %v; want v", got, err)
	}
	got[0] = 'x' // must not change the stored value
	again, _ := c.Get(ctx, "k")
	if string(again) != "v" {
		t.Fatalf("stored value changed through a returned slice: %q", again)
	}
	if err := c.Delete(ctx, "k"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := c.Get(ctx, "k"); !errors.Is(err, cache.ErrMiss) {
		t.Fatalf("get after delete = %v, want ErrMiss", err)
	}
	if err := c.Delete(ctx, "never-set"); err != nil {
		t.Fatalf("delete missing key: %v", err)
	}
}

func expiresAfterTTL(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	if err := c.Set(ctx, "short", []byte("v"), 100*time.Millisecond); err != nil {
		t.Fatalf("set: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := c.Get(ctx, "short")
		if errors.Is(err, cache.ErrMiss) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("entry still present after its TTL: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func getOrLoadLoadsOnce(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	var calls atomic.Int32
	load := func(context.Context) ([]byte, error) { calls.Add(1); return []byte("loaded"), nil }
	for i := 0; i < 2; i++ {
		v, err := c.GetOrLoad(ctx, "lo", ttl, load)
		if err != nil || string(v) != "loaded" {
			t.Fatalf("call %d = %q, %v", i, v, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("loader calls = %d, want 1", n)
	}
}

func singleFlight(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	const callers = 50
	var calls atomic.Int32
	start := make(chan struct{})
	load := func(context.Context) ([]byte, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return []byte("once"), nil
	}
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			v, err := c.GetOrLoad(ctx, "sf", ttl, load)
			if err == nil && string(v) != "once" {
				err = errors.New("wrong value " + string(v))
			}
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent caller: %v", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("loader calls = %d, want 1 for %d concurrent callers", n, callers)
	}
}

func negativeCaching(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	var calls atomic.Int32
	load := func(context.Context) ([]byte, error) { calls.Add(1); return nil, cache.ErrNotFound }
	for i := 0; i < 2; i++ {
		if _, err := c.GetOrLoad(ctx, "absent", ttl, load); !errors.Is(err, cache.ErrNotFound) {
			t.Fatalf("call %d = %v, want ErrNotFound", i, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("loader calls = %d, want 1 (negative result cached)", n)
	}
}

func loadErrorNotCached(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	boom := errors.New("source down")
	var calls int
	load := func(context.Context) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, boom
		}
		return []byte("ok"), nil
	}
	if _, err := c.GetOrLoad(ctx, "flaky", ttl, load); !errors.Is(err, boom) {
		t.Fatalf("first call = %v, want the loader error", err)
	}
	v, err := c.GetOrLoad(ctx, "flaky", ttl, load)
	if err != nil || string(v) != "ok" || calls != 2 {
		t.Fatalf("second call = %q, %v (loader calls %d); want ok after reload", v, err, calls)
	}
}

func invalidateTag(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	tag := cache.Tag{Namespace: "issues", Name: "project-7"}
	if err := c.Set(ctx, "tagged", []byte("old"), ttl, tag); err != nil {
		t.Fatalf("set tagged: %v", err)
	}
	if err := c.Set(ctx, "plain", []byte("keep"), ttl); err != nil {
		t.Fatalf("set plain: %v", err)
	}
	if err := c.Invalidate(ctx, tag.Namespace, tag.Name); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if _, err := c.Get(ctx, "tagged"); !errors.Is(err, cache.ErrMiss) {
		t.Fatalf("tagged entry after invalidate = %v, want ErrMiss", err)
	}
	if v, err := c.Get(ctx, "plain"); err != nil || string(v) != "keep" {
		t.Fatalf("untagged entry after invalidate = %q, %v", v, err)
	}
	v, err := c.GetOrLoad(ctx, "tagged", ttl, func(context.Context) ([]byte, error) { return []byte("new"), nil }, tag)
	if err != nil || string(v) != "new" {
		t.Fatalf("reload after invalidate = %q, %v", v, err)
	}
}

func rejectsNonPositiveTTL(t *testing.T, c cache.Cache) {
	ctx := context.Background()
	if err := c.Set(ctx, "z", []byte("v"), 0); err == nil {
		t.Fatal("Set with zero TTL succeeded")
	}
	if _, err := c.GetOrLoad(ctx, "z", 0, func(context.Context) ([]byte, error) { return []byte("v"), nil }); err == nil {
		t.Fatal("GetOrLoad with zero TTL succeeded")
	}
}

func closeIsIdempotent(t *testing.T, c cache.Cache) {
	if err := c.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}
