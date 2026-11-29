// Package memory is an in-process blobstore adapter for tests and single-process tools.
// Content lives in RAM and is lost on exit.
package memory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
)

type object struct {
	data []byte
	info blobstore.Info
}

// Store keeps objects in a map guarded by a mutex.
type Store struct {
	mu      sync.RWMutex
	objects map[string]object
}

var _ blobstore.Store = (*Store)(nil)

// New returns an empty store.
func New() *Store {
	return &Store{objects: make(map[string]object)}
}

func copyMeta(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Put reads exactly size bytes from body. The body is read before the lock is taken.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, opts blobstore.PutOptions) (blobstore.Info, error) {
	ct, err := blobstore.ValidatePut(key, size, opts)
	if err != nil {
		return blobstore.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return blobstore.Info{}, err
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(body, data); err != nil {
		return blobstore.Info{}, fmt.Errorf("%w: %v", blobstore.ErrSizeMismatch, err)
	}
	if n, _ := io.CopyN(io.Discard, body, 1); n > 0 {
		return blobstore.Info{}, blobstore.ErrSizeMismatch
	}
	info := blobstore.Info{Key: key, Size: size, ContentType: ct, Metadata: copyMeta(opts.Metadata), ModTime: time.Now().UTC()}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.objects[key]; exists && opts.IfNotExists {
		return blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrExists, key)
	}
	s.objects[key] = object{data: data, info: info}
	return cloneInfo(info), nil
}

// Get returns a reader over a copy of the stored bytes.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, blobstore.Info, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return nil, blobstore.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, blobstore.Info{}, err
	}
	s.mu.RLock()
	obj, ok := s.objects[key]
	s.mu.RUnlock()
	if !ok {
		return nil, blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrNotFound, key)
	}
	return io.NopCloser(bytes.NewReader(obj.data)), cloneInfo(obj.info), nil
}

// Stat returns the description of an object.
func (s *Store) Stat(ctx context.Context, key string) (blobstore.Info, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return blobstore.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return blobstore.Info{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, ok := s.objects[key]
	if !ok {
		return blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrNotFound, key)
	}
	return cloneInfo(obj.info), nil
}

// Delete removes an object. Missing objects are ignored.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := blobstore.ValidateKey(key); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

// List returns one page of keys in sorted order.
func (s *Store) List(ctx context.Context, prefix, cursor string, limit int) (blobstore.ListPage, error) {
	if err := blobstore.ValidateList(limit); err != nil {
		return blobstore.ListPage{}, err
	}
	if err := ctx.Err(); err != nil {
		return blobstore.ListPage{}, err
	}
	s.mu.RLock()
	keys := make([]string, 0)
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) && k > cursor {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	page := blobstore.ListPage{}
	for i, k := range keys {
		if i == limit {
			page.NextCursor = keys[limit-1]
			break
		}
		obj := s.objects[k]
		page.Items = append(page.Items, cloneInfo(obj.info))
	}
	s.mu.RUnlock()
	return page, nil
}

// PresignGet is not supported by this adapter.
func (s *Store) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	return "", blobstore.ErrPresignUnsupported
}

// PresignPut is not supported by this adapter.
func (s *Store) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	return "", blobstore.ErrPresignUnsupported
}

// cloneInfo returns a copy of info whose metadata map is not shared with the store.
func cloneInfo(info blobstore.Info) blobstore.Info {
	info.Metadata = copyMeta(info.Metadata)
	return info
}
