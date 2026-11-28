package noop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
	"github.com/jhonsferg/corelog/internal/platform/cache/noop"
)

func TestNoopStoresNothingAndAlwaysLoads(t *testing.T) {
	ctx := context.Background()
	c := noop.New()
	if err := c.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "k"); !errors.Is(err, cache.ErrMiss) {
		t.Fatalf("get = %v, want ErrMiss", err)
	}
	calls := 0
	load := func(context.Context) ([]byte, error) { calls++; return []byte("x"), nil }
	for i := 0; i < 2; i++ {
		if _, err := c.GetOrLoad(ctx, "k", time.Minute, load); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("loader calls = %d, want 2", calls)
	}
	if _, err := c.GetOrLoad(ctx, "n", time.Minute, func(context.Context) ([]byte, error) { return nil, cache.ErrNotFound }); !errors.Is(err, cache.ErrNotFound) {
		t.Fatalf("not found = %v", err)
	}
	if err := c.Invalidate(ctx, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}
