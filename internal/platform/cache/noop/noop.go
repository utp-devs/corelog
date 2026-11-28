// Package noop implements cache.Cache without storing anything. Every read misses
// and every GetOrLoad calls its loader, so the service always reads the source.
// It is the default driver.
package noop

import (
	"context"
	"errors"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
)

// Cache is the no-op implementation of cache.Cache.
type Cache struct{}

// New returns the no-op cache.
func New() *Cache { return &Cache{} }

// Get always misses.
func (*Cache) Get(context.Context, string) ([]byte, error) { return nil, cache.ErrMiss }

// Set validates the TTL and discards the value.
func (*Cache) Set(_ context.Context, _ string, _ []byte, ttl time.Duration, _ ...cache.Tag) error {
	return cache.ValidTTL(ttl)
}

// Delete does nothing.
func (*Cache) Delete(context.Context, string) error { return nil }

// GetOrLoad calls load and returns its result; negative results are not kept.
func (*Cache) GetOrLoad(ctx context.Context, _ string, ttl time.Duration, load cache.Loader, _ ...cache.Tag) ([]byte, error) {
	if err := cache.ValidTTL(ttl); err != nil {
		return nil, err
	}
	v, err := load(ctx)
	if errors.Is(err, cache.ErrNotFound) {
		return nil, cache.ErrNotFound
	}
	return v, err
}

// Invalidate does nothing.
func (*Cache) Invalidate(context.Context, string, string) error { return nil }

// Close does nothing.
func (*Cache) Close() error { return nil }
