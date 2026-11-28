package memory_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
	"github.com/jhonsferg/corelog/internal/platform/cache/cachetest"
	"github.com/jhonsferg/corelog/internal/platform/cache/memory"
)

func TestConformance(t *testing.T) {
	cachetest.Run(t, func(t *testing.T) cache.Cache {
		c := memory.New(memory.Options{Prefix: "test", NegativeTTL: time.Minute})
		t.Cleanup(func() { _ = c.Close() })
		return c
	})
}

func TestPrefixSeparatesKeysOfTwoCaches(t *testing.T) {
	ctx := context.Background()
	a := memory.New(memory.Options{Prefix: "svc-a"})
	b := memory.New(memory.Options{Prefix: "svc-b"})
	if err := a.Set(ctx, "k", []byte("a"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Get(ctx, "k"); err == nil {
		t.Fatal("key leaked across caches")
	}
}

func TestLRUBoundEvictsOldest(t *testing.T) {
	ctx := context.Background()
	c := memory.New(memory.Options{MaxEntries: 2})
	for _, k := range []string{"one", "two"} {
		if err := c.Set(ctx, k, []byte(k), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Get(ctx, "one"); err != nil { // "one" becomes most recent
		t.Fatal(err)
	}
	if err := c.Set(ctx, "three", []byte("3"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "two"); err == nil {
		t.Fatal("least recently used entry was not evicted")
	}
	if _, err := c.Get(ctx, "one"); err != nil {
		t.Fatalf("recently used entry evicted: %v", err)
	}
}

func TestBoundHoldsUnderManyKeys(t *testing.T) {
	ctx := context.Background()
	c := memory.New(memory.Options{MaxEntries: 5})
	for i := 0; i < 50; i++ {
		if err := c.Set(ctx, fmt.Sprint(i), []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	hits := 0
	for i := 0; i < 50; i++ {
		if _, err := c.Get(ctx, fmt.Sprint(i)); err == nil {
			hits++
		}
	}
	if hits != 5 {
		t.Fatalf("hits = %d, want 5 entries kept", hits)
	}
}
