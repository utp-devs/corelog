// Package blobstore is the object storage port of CoreLog. Attachments, avatars, logos,
// reports and exports are binary objects addressed by key. Domain code depends on Store
// only; adapters are chosen by configuration (BLOB_DRIVER):
//
//   - disk: files under a root directory, written atomically (default, no infrastructure);
//   - s3: any S3-compatible service, path-style addressing (Garage in deploy/compose/objectstore.yml);
//   - memory: in-process map for tests.
//
// Portability rules every adapter must follow:
//
//  1. Keys are slash-separated paths validated by ValidateKey. They never reach the
//     filesystem unchecked and never start a segment with a dot.
//  2. Put declares the size. An adapter stores exactly size bytes or nothing: a short body
//     fails with an error and a long body fails with ErrSizeMismatch.
//  3. No adapter relies on server-side encryption headers or object versioning. Durability
//     comes from the backup procedure, not from the backend's features.
//  4. Put overwrites unless PutOptions.IfNotExists is set. Overwrites replace the whole
//     object; readers never see a mix of two writes.
//  5. Metadata is limited to lowercase ASCII keys and printable ASCII values (ValidateMetadata),
//     so every backend accepts it unchanged.
//
// The conformance scenarios that check these rules are listed in the package blobstoretest.
package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// Sentinel errors. Adapters wrap them, so callers test with errors.Is.
var (
	// ErrNotFound is returned when no object exists under the key.
	ErrNotFound = errors.New("blobstore: object not found")
	// ErrExists is returned by Put with IfNotExists when the key is already taken.
	ErrExists = errors.New("blobstore: object already exists")
	// ErrInvalidKey is returned for keys that fail ValidateKey.
	ErrInvalidKey = errors.New("blobstore: invalid key")
	// ErrInvalidMetadata is returned for content types or metadata that fail validation.
	ErrInvalidMetadata = errors.New("blobstore: invalid content type or metadata")
	// ErrSizeMismatch is returned when the body length differs from the declared size.
	ErrSizeMismatch = errors.New("blobstore: body length differs from the declared size")
	// ErrPresignUnsupported is returned by adapters that cannot issue presigned URLs (disk, memory).
	ErrPresignUnsupported = errors.New("blobstore: this adapter cannot issue presigned URLs")
	// ErrInvalidArgument is returned for negative sizes, bad list limits and bad expiries.
	ErrInvalidArgument = errors.New("blobstore: invalid argument")
)

const (
	// MaxKeyLength is the longest key in bytes.
	MaxKeyLength = 1024
	// DefaultContentType is used when Put receives an empty content type.
	DefaultContentType = "application/octet-stream"
	// MaxContentTypeLength bounds the content type.
	MaxContentTypeLength = 255
	// MaxMetadataBytes bounds the sum of metadata keys and values.
	MaxMetadataBytes = 2048
	// MaxPresignExpiry is the longest validity of a presigned URL (the S3 limit).
	MaxPresignExpiry = 7 * 24 * time.Hour
	// MaxListLimit is the largest page List returns.
	MaxListLimit = 1000
)

// Info describes a stored object. List fills Key, Size and ModTime; Stat and Get also fill
// ContentType and Metadata.
type Info struct {
	Key         string
	Size        int64
	ContentType string
	Metadata    map[string]string
	ModTime     time.Time
}

// PutOptions carries the optional parts of a Put.
type PutOptions struct {
	// ContentType is stored with the object. Empty means DefaultContentType.
	ContentType string
	// Metadata is stored with the object. Keys must match ValidateMetadata rules.
	Metadata map[string]string
	// IfNotExists makes Put fail with ErrExists instead of overwriting. It is atomic on disk
	// and memory. On S3 it is a check before the upload, so two racing writers can both pass it.
	IfNotExists bool
}

// ListPage is one page of List results, sorted by key.
type ListPage struct {
	Items []Info
	// NextCursor is the value to pass as cursor for the next page. Empty means the last page.
	NextCursor string
}

// Writer stores and removes objects.
type Writer interface {
	// Put stores exactly size bytes read from body under key and returns the stored description.
	Put(ctx context.Context, key string, body io.Reader, size int64, opts PutOptions) (Info, error)
	// Delete removes the object. Deleting a missing object is not an error.
	Delete(ctx context.Context, key string) error
}

// Reader reads objects and their descriptions.
type Reader interface {
	// Get returns the content as a stream and its description. The caller closes the reader.
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)
	// Stat returns the description of an object, or ErrNotFound.
	Stat(ctx context.Context, key string) (Info, error)
}

// Lister enumerates objects by key prefix.
type Lister interface {
	// List returns up to limit objects whose key starts with prefix and sorts after cursor.
	// Pass an empty cursor for the first page and ListPage.NextCursor afterwards.
	List(ctx context.Context, prefix, cursor string, limit int) (ListPage, error)
}

// Presigner issues time-limited URLs that reach an object without CoreLog credentials.
type Presigner interface {
	// PresignGet returns a URL that downloads the object until expiry.
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
	// PresignPut returns a URL that uploads the object until expiry.
	PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error)
}

// Store is the complete port for binary objects. Consumers should depend on the smallest
// interface they use (Reader, Writer, Lister or Presigner).
type Store interface {
	Writer
	Reader
	Lister
	Presigner
}

var metadataKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// forbiddenKeyRunes are rejected in every key: backslash, control characters and the
// characters that Windows filesystems refuse, so one key works on every adapter.
const forbiddenKeyRunes = `\<>:"|?*`

// ValidateKey accepts keys made of non-empty segments separated by "/". It rejects leading or
// trailing slashes, empty segments, segments starting with a dot (so "." and ".." are
// rejected too), forbidden characters and keys longer than MaxKeyLength bytes.
func ValidateKey(key string) error {
	if key == "" || len(key) > MaxKeyLength {
		return fmt.Errorf("%w: length must be between 1 and %d bytes", ErrInvalidKey, MaxKeyLength)
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return fmt.Errorf("%w: no leading or trailing slash", ErrInvalidKey)
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(forbiddenKeyRunes, r) {
			return fmt.Errorf("%w: character %q is not allowed", ErrInvalidKey, r)
		}
	}
	for _, seg := range strings.Split(key, "/") {
		switch {
		case seg == "":
			return fmt.Errorf("%w: empty segment", ErrInvalidKey)
		case strings.HasPrefix(seg, "."):
			return fmt.Errorf("%w: segments must not start with a dot", ErrInvalidKey)
		}
	}
	return nil
}

// ValidateMetadata checks a content type and a metadata map. Metadata keys are 1 to 63
// characters of lowercase letters, digits and hyphens; values are printable ASCII up to 256
// characters; the total size is bounded by MaxMetadataBytes.
func ValidateMetadata(contentType string, metadata map[string]string) error {
	if len(contentType) > MaxContentTypeLength {
		return fmt.Errorf("%w: content type longer than %d bytes", ErrInvalidMetadata, MaxContentTypeLength)
	}
	if !printableASCII(contentType) {
		return fmt.Errorf("%w: content type must be printable ASCII", ErrInvalidMetadata)
	}
	total := len(contentType)
	for k, v := range metadata {
		if !metadataKeyPattern.MatchString(k) {
			return fmt.Errorf("%w: metadata key %q must be 1 to 63 lowercase letters, digits or hyphens", ErrInvalidMetadata, k)
		}
		if len(v) > 256 || !printableASCII(v) {
			return fmt.Errorf("%w: metadata value for %q must be printable ASCII up to 256 bytes", ErrInvalidMetadata, k)
		}
		total += len(k) + len(v)
	}
	if total > MaxMetadataBytes {
		return fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidMetadata, MaxMetadataBytes)
	}
	return nil
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// ValidatePut checks the arguments shared by every adapter and returns the effective content type.
func ValidatePut(key string, size int64, opts PutOptions) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	if size < 0 {
		return "", fmt.Errorf("%w: size must not be negative", ErrInvalidArgument)
	}
	ct := opts.ContentType
	if ct == "" {
		ct = DefaultContentType
	}
	if err := ValidateMetadata(ct, opts.Metadata); err != nil {
		return "", err
	}
	return ct, nil
}

// ValidateList checks the limit of a List call.
func ValidateList(limit int) error {
	if limit < 1 || limit > MaxListLimit {
		return fmt.Errorf("%w: list limit must be between 1 and %d", ErrInvalidArgument, MaxListLimit)
	}
	return nil
}

// ValidateExpiry checks the validity of a presigned URL.
func ValidateExpiry(expiry time.Duration) error {
	if expiry <= 0 || expiry > MaxPresignExpiry {
		return fmt.Errorf("%w: presign expiry must be between 1 second and 7 days", ErrInvalidArgument)
	}
	return nil
}
