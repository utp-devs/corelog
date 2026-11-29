// Package disk is the default blobstore adapter: every object is one file under a root directory.
//
// File format: a 4-byte big-endian header length, a JSON header (size, content type, metadata),
// then the content. Header and content live in the same file, so one rename publishes both and
// a reader never sees a content type from one write with the bytes of another.
//
// Writes go to a temporary file under <root>/.tmp, are flushed, then renamed onto the final path.
// Keys cannot start a segment with a dot, so the .tmp directory never collides with an object.
// Path traversal is impossible: keys are validated by blobstore.ValidateKey and the resulting path
// is checked to stay inside the root.
//
// Presigned URLs are not supported: they return blobstore.ErrPresignUnsupported.
package disk

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
)

const (
	tmpDirName     = ".tmp"
	maxHeaderBytes = 64 << 10
)

type header struct {
	Size        int64             `json:"size"`
	ContentType string            `json:"content_type"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Store keeps objects under root.
type Store struct {
	root string
}

var _ blobstore.Store = (*Store)(nil)

// New returns a store rooted at dir. The directory is created if it does not exist.
func New(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: disk root must not be empty", blobstore.ErrInvalidArgument)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("disk: resolve root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(abs, tmpDirName), 0o750); err != nil {
		return nil, fmt.Errorf("disk: create root: %w", err)
	}
	return &Store{root: abs}, nil
}

// objectPath maps a validated key to a path inside the root and double-checks containment.
func (s *Store) objectPath(key string) (string, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return "", err
	}
	p := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", blobstore.ErrInvalidKey
	}
	return p, nil
}

func writeHeader(w io.Writer, h header) error {
	raw, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("disk: encode header: %w", err)
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(raw)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

// readHeader leaves f positioned at the first content byte.
func readHeader(f *os.File) (header, error) {
	var n [4]byte
	if _, err := io.ReadFull(f, n[:]); err != nil {
		return header{}, fmt.Errorf("disk: read header length: %w", err)
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > maxHeaderBytes {
		return header{}, fmt.Errorf("disk: corrupt header length %d", size)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(f, raw); err != nil {
		return header{}, fmt.Errorf("disk: read header: %w", err)
	}
	var h header
	if err := json.Unmarshal(raw, &h); err != nil {
		return header{}, fmt.Errorf("disk: decode header: %w", err)
	}
	return h, nil
}

func notFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func infoFrom(key string, h header, st fs.FileInfo) blobstore.Info {
	return blobstore.Info{Key: key, Size: h.Size, ContentType: h.ContentType, Metadata: h.Metadata, ModTime: st.ModTime().UTC()}
}

// Put writes the object atomically. With IfNotExists the temporary file is hard-linked to the
// final path, which fails if the path exists; that makes the check and the write one step.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, opts blobstore.PutOptions) (blobstore.Info, error) {
	ct, err := blobstore.ValidatePut(key, size, opts)
	if err != nil {
		return blobstore.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return blobstore.Info{}, err
	}
	final, err := s.objectPath(key)
	if err != nil {
		return blobstore.Info{}, err
	}
	tmpDir := filepath.Join(s.root, tmpDirName)
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: create directory: %w", err)
	}
	tmp, err := os.CreateTemp(tmpDir, "put-*")
	if err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	h := header{Size: size, ContentType: ct, Metadata: opts.Metadata}
	if err := writeHeader(tmp, h); err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: write header: %w", err)
	}
	n, err := io.CopyN(tmp, body, size)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return blobstore.Info{}, fmt.Errorf("%w: got %d bytes, declared %d", blobstore.ErrSizeMismatch, n, size)
		}
		return blobstore.Info{}, fmt.Errorf("disk: write content: %w", err)
	}
	if extra, _ := io.CopyN(io.Discard, body, 1); extra > 0 {
		return blobstore.Info{}, blobstore.ErrSizeMismatch
	}
	if err := ctx.Err(); err != nil {
		return blobstore.Info{}, err
	}
	if err := tmp.Sync(); err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: flush: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: close: %w", err)
	}
	if opts.IfNotExists {
		if err := os.Link(tmpName, final); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrExists, key)
			}
			return blobstore.Info{}, fmt.Errorf("disk: publish: %w", err)
		}
	} else if err := replace(tmpName, final); err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: publish: %w", err)
	}
	committed = true
	_ = os.Remove(tmpName)
	st, err := os.Stat(final)
	if err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: stat: %w", err)
	}
	return infoFrom(key, h, st), nil
}

// Get opens the object. The returned reader is the open file positioned at the content.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, blobstore.Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, blobstore.Info{}, err
	}
	p, err := s.objectPath(key)
	if err != nil {
		return nil, blobstore.Info{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		if notFound(err) {
			return nil, blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrNotFound, key)
		}
		return nil, blobstore.Info{}, fmt.Errorf("disk: open: %w", err)
	}
	h, err := readHeader(f)
	if err != nil {
		_ = f.Close()
		return nil, blobstore.Info{}, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, blobstore.Info{}, fmt.Errorf("disk: stat: %w", err)
	}
	return f, infoFrom(key, h, st), nil
}

// Stat reads the header only.
func (s *Store) Stat(ctx context.Context, key string) (blobstore.Info, error) {
	if err := ctx.Err(); err != nil {
		return blobstore.Info{}, err
	}
	p, err := s.objectPath(key)
	if err != nil {
		return blobstore.Info{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		if notFound(err) {
			return blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrNotFound, key)
		}
		return blobstore.Info{}, fmt.Errorf("disk: open: %w", err)
	}
	defer func() { _ = f.Close() }()
	h, err := readHeader(f)
	if err != nil {
		return blobstore.Info{}, err
	}
	st, err := f.Stat()
	if err != nil {
		return blobstore.Info{}, fmt.Errorf("disk: stat: %w", err)
	}
	return infoFrom(key, h, st), nil
}

// Delete removes the file. A missing object is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := s.objectPath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !notFound(err) {
		return fmt.Errorf("disk: delete: %w", err)
	}
	return nil
}

// List walks the directory that contains the prefix, filters by prefix and cursor, and sorts.
// Each call walks the tree again; this adapter suits small and medium stores, not millions of keys.
func (s *Store) List(ctx context.Context, prefix, cursor string, limit int) (blobstore.ListPage, error) {
	if err := blobstore.ValidateList(limit); err != nil {
		return blobstore.ListPage{}, err
	}
	if err := ctx.Err(); err != nil {
		return blobstore.ListPage{}, err
	}
	base := s.root
	if i := strings.LastIndex(prefix, "/"); i > 0 {
		base = filepath.Join(s.root, filepath.FromSlash(prefix[:i]))
	}
	var keys []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if notFound(err) && p == base {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			if p != s.root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if blobstore.ValidateKey(key) != nil || !strings.HasPrefix(key, prefix) || key <= cursor {
			return nil
		}
		keys = append(keys, key)
		return nil
	})
	if err != nil {
		return blobstore.ListPage{}, fmt.Errorf("disk: list: %w", err)
	}
	sort.Strings(keys)
	page := blobstore.ListPage{}
	if len(keys) > limit {
		page.NextCursor = keys[limit-1]
		keys = keys[:limit]
	}
	for _, k := range keys {
		info, err := s.Stat(ctx, k)
		if errors.Is(err, blobstore.ErrNotFound) {
			continue // deleted between the walk and the stat
		}
		if err != nil {
			return blobstore.ListPage{}, err
		}
		page.Items = append(page.Items, info)
	}
	return page, nil
}

// PresignGet is not supported by the disk adapter.
func (s *Store) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	return "", blobstore.ErrPresignUnsupported
}

// PresignPut is not supported by the disk adapter.
func (s *Store) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	return "", blobstore.ErrPresignUnsupported
}

// Windows refuses to replace a file that another goroutine or process has open, and concurrent
// writers to one key briefly hit that case. Permission errors are therefore retried a few times
// with a short, growing pause; other errors are returned at once.
const (
	replaceAttempts = 20
	replaceBackoff  = 2 * time.Millisecond
)

func replace(from, to string) error {
	var err error
	for attempt := 0; attempt < replaceAttempts; attempt++ {
		err = os.Rename(from, to)
		if err == nil || !errors.Is(err, fs.ErrPermission) {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * replaceBackoff)
	}
	return err
}
