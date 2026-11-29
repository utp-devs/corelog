// Package s3 is the blobstore adapter for S3-compatible services (Garage, SeaweedFS, MinIO, AWS).
//
// The client is github.com/minio/minio-go/v7. It was chosen over the AWS SDK for Go v2 because it
// adds about a dozen transitive modules instead of the SDK's large set, and it works with any
// S3 endpoint through a plain host and port. Addressing is path-style by default
// (http://host:port/bucket/key), which Garage serves without wildcard DNS.
//
// The adapter never sends server-side encryption or versioning headers, so a backend that ignores
// them (Garage) behaves the same as one that honours them. The bucket must exist: the adapter does
// not create buckets.
//
// IfNotExists is a Stat before the upload, not an atomic conditional write: two concurrent writers
// can both pass the check. Callers that need atomicity must use a unique key.
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
)

const metaPrefix = "x-amz-meta-"

// Config holds the connection settings of the adapter.
type Config struct {
	// Endpoint is the base URL of the service, for example http://garage:3900. No path.
	Endpoint string
	// Region is the signing region. Garage defaults to "garage".
	Region string
	// Bucket is the existing bucket that holds the objects.
	Bucket string
	// AccessKey and SecretKey are the static credentials. They are never logged.
	AccessKey string
	SecretKey string
	// Transport is the HTTP transport of the client. Nil means the SDK default. Wrap it to add
	// HTTP tracing: the request context carries the span created by WithTracing.
	Transport http.RoundTripper
	// PathStyle selects http://endpoint/bucket/key addressing instead of virtual-host addressing.
	PathStyle bool
}

// Store is an S3 bucket.
type Store struct {
	client *minio.Client
	bucket string
}

var _ blobstore.Store = (*Store)(nil)

// New validates the configuration and builds the client. No request is sent.
func New(cfg Config) (*Store, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("%w: endpoint must be an http or https URL", blobstore.ErrInvalidArgument)
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("%w: endpoint must not contain a path", blobstore.ErrInvalidArgument)
	}
	if cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("%w: bucket and credentials are required", blobstore.ErrInvalidArgument)
	}
	lookup := minio.BucketLookupDNS
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       u.Scheme == "https",
		Transport:    cfg.Transport,
		Region:       cfg.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("s3: create client: %w", err)
	}
	return &Store{client: client, bucket: cfg.Bucket}, nil
}

// mapErr turns an SDK error into the port error for a missing object.
func mapErr(err error, key string) error {
	if err == nil {
		return nil
	}
	resp := minio.ToErrorResponse(err)
	if resp.Code == "NoSuchKey" || resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s", blobstore.ErrNotFound, key)
	}
	return fmt.Errorf("s3: %w", err)
}

func infoFrom(key string, oi minio.ObjectInfo) blobstore.Info {
	return blobstore.Info{
		Key:         key,
		Size:        oi.Size,
		ContentType: oi.ContentType,
		Metadata:    userMetadata(oi),
		ModTime:     oi.LastModified.UTC(),
	}
}

// Put uploads exactly size bytes. If the body is longer than declared, the object is removed
// again and ErrSizeMismatch is returned, because the SDK would otherwise silently truncate it.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, opts blobstore.PutOptions) (blobstore.Info, error) {
	ct, err := blobstore.ValidatePut(key, size, opts)
	if err != nil {
		return blobstore.Info{}, err
	}
	if opts.IfNotExists {
		if _, err := s.Stat(ctx, key); err == nil {
			return blobstore.Info{}, fmt.Errorf("%w: %s", blobstore.ErrExists, key)
		} else if !errors.Is(err, blobstore.ErrNotFound) {
			return blobstore.Info{}, err
		}
	}
	limited := io.LimitReader(body, size)
	_, err = s.client.PutObject(ctx, s.bucket, key, limited, size, minio.PutObjectOptions{
		ContentType:  ct,
		UserMetadata: opts.Metadata,
	})
	if err != nil {
		return blobstore.Info{}, fmt.Errorf("s3: put: %w", err)
	}
	if extra, _ := io.CopyN(io.Discard, body, 1); extra > 0 {
		_ = s.Delete(ctx, key)
		return blobstore.Info{}, blobstore.ErrSizeMismatch
	}
	return s.Stat(ctx, key)
}

// Get returns the object stream. The metadata comes from a HEAD request first, so a missing
// object is reported before any byte is read.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, blobstore.Info, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return nil, blobstore.Info{}, err
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, blobstore.Info{}, mapErr(err, key)
	}
	st, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, blobstore.Info{}, mapErr(err, key)
	}
	return obj, infoFrom(key, st), nil
}

// Stat issues a HEAD request.
func (s *Store) Stat(ctx context.Context, key string) (blobstore.Info, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return blobstore.Info{}, err
	}
	st, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return blobstore.Info{}, mapErr(err, key)
	}
	return infoFrom(key, st), nil
}

// Delete removes the object. S3 answers 204 for missing keys, so no extra check is needed.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := blobstore.ValidateKey(key); err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("s3: delete: %w", err)
	}
	return nil
}

// List uses StartAfter for the cursor. ContentType and Metadata are not returned by listing;
// call Stat for them.
func (s *Store) List(ctx context.Context, prefix, cursor string, limit int) (blobstore.ListPage, error) {
	if err := blobstore.ValidateList(limit); err != nil {
		return blobstore.ListPage{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix:     prefix,
		StartAfter: cursor,
		Recursive:  true,
		MaxKeys:    limit + 1,
	})
	var items []blobstore.Info
	for oi := range ch {
		if oi.Err != nil {
			return blobstore.ListPage{}, fmt.Errorf("s3: list: %w", oi.Err)
		}
		items = append(items, blobstore.Info{Key: oi.Key, Size: oi.Size, ModTime: oi.LastModified.UTC()})
		if len(items) > limit {
			break
		}
	}
	page := blobstore.ListPage{}
	if len(items) > limit {
		page.NextCursor = items[limit-1].Key
		items = items[:limit]
	}
	page.Items = items
	return page, nil
}

// PresignGet returns a time-limited download URL.
func (s *Store) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return "", err
	}
	if err := blobstore.ValidateExpiry(expiry); err != nil {
		return "", err
	}
	u, err := s.client.PresignedGetObject(ctx, s.bucket, key, expiry, nil)
	if err != nil {
		return "", fmt.Errorf("s3: presign get: %w", err)
	}
	return u.String(), nil
}

// PresignPut returns a time-limited upload URL. The URL accepts any body; the caller must check
// what was uploaded (Stat) before trusting it.
func (s *Store) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if err := blobstore.ValidateKey(key); err != nil {
		return "", err
	}
	if err := blobstore.ValidateExpiry(expiry); err != nil {
		return "", err
	}
	u, err := s.client.PresignedPutObject(ctx, s.bucket, key, expiry)
	if err != nil {
		return "", fmt.Errorf("s3: presign put: %w", err)
	}
	return u.String(), nil
}

// userMetadata returns the custom metadata of a described object with lowercase keys and without
// the x-amz-meta- prefix. Stat and Get expose the raw response headers in Metadata, which is the
// authoritative source. Listings carry no headers; UserMetadata is used then, with or without
// the prefix depending on the server.
func userMetadata(oi minio.ObjectInfo) map[string]string {
	out := make(map[string]string)
	for k, vals := range oi.Metadata {
		if lk := strings.ToLower(k); strings.HasPrefix(lk, metaPrefix) && len(vals) > 0 {
			out[strings.TrimPrefix(lk, metaPrefix)] = vals[0]
		}
	}
	if len(out) == 0 {
		for k, v := range oi.UserMetadata {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "content-") {
				continue
			}
			out[strings.TrimPrefix(lk, metaPrefix)] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
