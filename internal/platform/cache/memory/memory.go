// Package memory implements cache.Cache inside one process with a bounded LRU.
// Entries expire by TTL, tags are checked by version number on every read, and
// concurrent loads of one key are collapsed into a single call (single-flight).
// Values are copied on the way in and out, so callers cannot change stored bytes.
package memory

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
)

// DefaultMaxEntries bounds the cache when Options.MaxEntries is not positive.
const DefaultMaxEntries = 10000

// ErrClosed is returned by operations on a closed cache.
var ErrClosed = errors.New("cache: closed")

// Options configures the cache.
type Options struct {
	// Prefix is prepended to every key and tag. It names the owning service.
	Prefix string
	// MaxEntries is the LRU bound. Default DefaultMaxEntries.
	MaxEntries int
	// NegativeTTL is how long a not-found result is remembered. Zero disables negative caching.
	NegativeTTL time.Duration
}

// Cache is the in-memory implementation of cache.Cache.
type Cache struct {
	opts Options
	now  func() time.Time

	mu       sync.Mutex
	closed   bool
	ll       *list.List // front is the most recently used
	items    map[string]*list.Element
	versions map[string]uint64 // tag id -> current version
	flights  map[string]*flight
}

type entry struct {
	key      string
	value    []byte
	negative bool
	expires  time.Time
	tags     []tagVersion
}

type tagVersion struct {
	id      string
	version uint64
}

type flight struct {
	done  chan struct{}
	value []byte
	err   error
}

// New returns an empty cache.
func New(opts Options) *Cache {
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = DefaultMaxEntries
	}
	return &Cache{
		opts:     opts,
		now:      time.Now,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
		versions: make(map[string]uint64),
		flights:  make(map[string]*flight),
	}
}

func (c *Cache) fullKey(key string) string { return c.opts.Prefix + ":" + key }

func (c *Cache) tagID(t cache.Tag) string {
	return c.opts.Prefix + ":tag:" + t.Namespace + "/" + t.Name
}

// Get returns a copy of the value, cache.ErrMiss or cache.ErrNotFound.
func (c *Cache) Get(_ context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	return c.get(c.fullKey(key))
}

// get must be called with mu held.
func (c *Cache) get(full string) ([]byte, error) {
	el, ok := c.items[full]
	if !ok {
		return nil, cache.ErrMiss
	}
	e := el.Value.(*entry)
	if !c.now().Before(e.expires) || c.stale(e) {
		c.remove(el)
		return nil, cache.ErrMiss
	}
	c.ll.MoveToFront(el)
	if e.negative {
		return nil, cache.ErrNotFound
	}
	return append([]byte(nil), e.value...), nil
}

// stale reports whether an invalidation happened after e was stored.
func (c *Cache) stale(e *entry) bool {
	for _, tv := range e.tags {
		if c.versions[tv.id] != tv.version {
			return true
		}
	}
	return false
}

// Set stores a copy of value for ttl.
func (c *Cache) Set(_ context.Context, key string, value []byte, ttl time.Duration, tags ...cache.Tag) error {
	if err := cache.ValidTTL(ttl); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	c.store(c.fullKey(key), value, false, ttl, tags)
	return nil
}

// store must be called with mu held.
func (c *Cache) store(full string, value []byte, negative bool, ttl time.Duration, tags []cache.Tag) {
	if el, ok := c.items[full]; ok {
		c.remove(el)
	}
	e := &entry{
		key:      full,
		value:    append([]byte(nil), value...),
		negative: negative,
		expires:  c.now().Add(ttl),
	}
	for _, t := range tags {
		id := c.tagID(t)
		e.tags = append(e.tags, tagVersion{id: id, version: c.versions[id]})
	}
	c.items[full] = c.ll.PushFront(e)
	for c.ll.Len() > c.opts.MaxEntries {
		c.remove(c.ll.Back())
	}
}

// remove must be called with mu held.
func (c *Cache) remove(el *list.Element) {
	e := el.Value.(*entry)
	delete(c.items, e.key)
	c.ll.Remove(el)
}

// Delete removes the entry.
func (c *Cache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if el, ok := c.items[c.fullKey(key)]; ok {
		c.remove(el)
	}
	return nil
}

// Invalidate bumps the version of the tag, so entries stored with it miss from now on.
func (c *Cache) Invalidate(_ context.Context, namespace, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	c.versions[c.tagID(cache.Tag{Namespace: namespace, Name: name})]++
	return nil
}

// GetOrLoad returns the cached value or loads it once for all concurrent callers.
func (c *Cache) GetOrLoad(ctx context.Context, key string, ttl time.Duration, load cache.Loader, tags ...cache.Tag) ([]byte, error) {
	if err := cache.ValidTTL(ttl); err != nil {
		return nil, err
	}
	v, err := c.Get(ctx, key)
	if err == nil || errors.Is(err, cache.ErrNotFound) {
		return v, err
	}
	if !errors.Is(err, cache.ErrMiss) {
		return nil, err
	}

	full := c.fullKey(key)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	if f, ok := c.flights[full]; ok {
		c.mu.Unlock()
		return waitFlight(ctx, f)
	}
	f := &flight{done: make(chan struct{})}
	c.flights[full] = f
	c.mu.Unlock()

	c.runFlight(ctx, full, f, ttl, load, tags)
	return f.value, f.err
}

// runFlight performs the load for one key and publishes the result to waiters.
func (c *Cache) runFlight(ctx context.Context, full string, f *flight, ttl time.Duration, load cache.Loader, tags []cache.Tag) {
	defer func() {
		c.mu.Lock()
		delete(c.flights, full)
		c.mu.Unlock()
		close(f.done)
	}()

	// Another flight may have stored the value between our miss and this flight.
	c.mu.Lock()
	cached, err := c.get(full)
	c.mu.Unlock()
	if err == nil {
		f.value = cached
		return
	}
	if errors.Is(err, cache.ErrNotFound) {
		f.err = cache.ErrNotFound
		return
	}

	v, lerr := load(ctx)
	switch {
	case errors.Is(lerr, cache.ErrNotFound):
		f.err = cache.ErrNotFound
		if c.opts.NegativeTTL > 0 {
			c.mu.Lock()
			if !c.closed {
				c.store(full, nil, true, c.opts.NegativeTTL, tags)
			}
			c.mu.Unlock()
		}
	case lerr != nil:
		f.err = lerr
	default:
		f.value = append([]byte(nil), v...)
		c.mu.Lock()
		if !c.closed {
			c.store(full, v, false, ttl, tags)
		}
		c.mu.Unlock()
	}
}

func waitFlight(ctx context.Context, f *flight) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.done:
	}
	if f.err != nil {
		return nil, f.err
	}
	return append([]byte(nil), f.value...), nil
}

// Close drops every entry and rejects later calls. It is idempotent.
func (c *Cache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.ll.Init()
	c.items = make(map[string]*list.Element)
	c.versions = make(map[string]uint64)
	return nil
}
