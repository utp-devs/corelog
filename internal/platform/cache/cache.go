// Package cache is the caching port of CoreLog. Services use Cache for values
// that are expensive to load. Adapters (memory, noop, later redis or valkey)
// implement it and are chosen by configuration (CACHE_DRIVER).
//
// Semantics every adapter follows:
//
//   - Keys are stored under the Prefix the adapter was opened with, so two
//     services sharing one backend never see each other's keys.
//   - Every entry has a TTL. Expired entries are never returned.
//   - GetOrLoad is single-flight per key: concurrent callers that miss share one
//     load. A load that returns ErrNotFound is cached as a negative entry for the
//     adapter's negative TTL, so repeated misses do not reach the source. Other
//     load errors are returned and not cached.
//   - Tags group entries for invalidation. Invalidate(namespace, name) makes every
//     entry stored with that tag miss from then on. Entries stored without tags are
//     not affected.
package cache

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrMiss means the key is absent or expired.
	ErrMiss = errors.New("cache: miss")
	// ErrNotFound means the key holds a negative entry (the source reported that
	// nothing exists), or a loader reported ErrNotFound.
	ErrNotFound = errors.New("cache: not found")
	// ErrInvalidTTL is returned when a TTL is not positive.
	ErrInvalidTTL = errors.New("cache: ttl must be positive")
)

// Tag names a group of entries for invalidation.
type Tag struct {
	Namespace string
	Name      string
}

// Loader produces the value for a key that is not cached. Return ErrNotFound
// when the source has no value; that outcome is cached negatively.
type Loader func(ctx context.Context) ([]byte, error)

// Cache is the port used by services.
type Cache interface {
	// Get returns the cached value. It returns ErrMiss when there is no entry and
	// ErrNotFound for a negative entry.
	Get(ctx context.Context, key string) ([]byte, error)
	// Set stores value for ttl with the given tags.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags ...Tag) error
	// Delete removes the entry, negative or not. Deleting an absent key is not an error.
	Delete(ctx context.Context, key string) error
	// GetOrLoad returns the cached value, or calls load once for all concurrent
	// callers, stores the result for ttl with tags, and returns it.
	GetOrLoad(ctx context.Context, key string, ttl time.Duration, load Loader, tags ...Tag) ([]byte, error)
	// Invalidate makes every entry stored with the tag Namespace/Name miss.
	Invalidate(ctx context.Context, namespace, name string) error
	// Close releases the adapter's resources. It is idempotent.
	Close() error
}

// ValidTTL reports whether ttl can be used for Set.
func ValidTTL(ttl time.Duration) error {
	if ttl <= 0 {
		return ErrInvalidTTL
	}
	return nil
}
