package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Attribute names set on every blobstore span. Object keys, presigned URLs, credentials and
// query strings are never recorded: a key is represented by a short hash only.
const (
	attrBackend  = "blobstore.backend"
	attrOp       = "blobstore.operation"
	attrSize     = "blobstore.size_bytes"
	attrKeyHash  = "blobstore.key_hash"
	attrResult   = "blobstore.result"
	spanNameBase = "blobstore."
)

// tracedStore decorates a Store with one span per operation.
type tracedStore struct {
	next    Store
	backend string
	tracer  trace.Tracer
}

var _ Store = (*tracedStore)(nil)

// WithTracing wraps next so that every operation starts a span named blobstore.<Operation>.
// backend names the adapter (disk, s3 or memory). The context passed to the adapter carries the
// span, so the adapter's own calls (for example HTTP requests made by an S3 client) become children.
func WithTracing(next Store, backend string, tracer trace.Tracer) Store {
	return &tracedStore{next: next, backend: backend, tracer: tracer}
}

// start opens the span for one operation. The key is hashed before it becomes an attribute.
func (t *tracedStore) start(ctx context.Context, op, key string) (context.Context, trace.Span) {
	ctx, span := t.tracer.Start(ctx, spanNameBase+op, trace.WithAttributes(
		attribute.String(attrBackend, t.backend),
		attribute.String(attrOp, op),
		attribute.String(attrKeyHash, keyHash(key)),
	))
	return ctx, span
}

// end records the outcome. Errors are recorded with their class only, because the wrapped
// message can contain the key.
func end(span trace.Span, size int64, err error) {
	result := resultOf(err)
	span.SetAttributes(attribute.String(attrResult, result))
	if size >= 0 {
		span.SetAttributes(attribute.Int64(attrSize, size))
	}
	if err != nil {
		span.RecordError(errors.New(result))
		span.SetStatus(codes.Error, result)
	}
	span.End()
}

func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

func resultOf(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrExists):
		return "exists"
	case errors.Is(err, ErrInvalidKey), errors.Is(err, ErrInvalidMetadata), errors.Is(err, ErrInvalidArgument):
		return "invalid_argument"
	case errors.Is(err, ErrSizeMismatch):
		return "size_mismatch"
	case errors.Is(err, ErrPresignUnsupported):
		return "presign_unsupported"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	default:
		return "error"
	}
}

// Put traces an upload and records the declared size.
func (t *tracedStore) Put(ctx context.Context, key string, body io.Reader, size int64, opts PutOptions) (Info, error) {
	ctx, span := t.start(ctx, "Put", key)
	info, err := t.next.Put(ctx, key, body, size, opts)
	end(span, size, err)
	return info, err
}

// Get traces the open of the stream. Bytes read later are not part of the span.
func (t *tracedStore) Get(ctx context.Context, key string) (io.ReadCloser, Info, error) {
	ctx, span := t.start(ctx, "Get", key)
	rc, info, err := t.next.Get(ctx, key)
	end(span, sizeOf(info, err), err)
	return rc, info, err
}

// Stat traces a metadata lookup.
func (t *tracedStore) Stat(ctx context.Context, key string) (Info, error) {
	ctx, span := t.start(ctx, "Stat", key)
	info, err := t.next.Stat(ctx, key)
	end(span, sizeOf(info, err), err)
	return info, err
}

// Delete traces a removal.
func (t *tracedStore) Delete(ctx context.Context, key string) error {
	ctx, span := t.start(ctx, "Delete", key)
	err := t.next.Delete(ctx, key)
	end(span, -1, err)
	return err
}

// List traces a page listing. The span has no key attribute because a prefix is user input.
func (t *tracedStore) List(ctx context.Context, prefix, cursor string, limit int) (ListPage, error) {
	ctx, span := t.tracer.Start(ctx, spanNameBase+"List", trace.WithAttributes(
		attribute.String(attrBackend, t.backend),
		attribute.String(attrOp, "List"),
	))
	page, err := t.next.List(ctx, prefix, cursor, limit)
	end(span, -1, err)
	return page, err
}

// PresignGet traces URL generation. The URL itself is never recorded.
func (t *tracedStore) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	ctx, span := t.start(ctx, "PresignGet", key)
	u, err := t.next.PresignGet(ctx, key, expiry)
	end(span, -1, err)
	return u, err
}

// PresignPut traces URL generation. The URL itself is never recorded.
func (t *tracedStore) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	ctx, span := t.start(ctx, "PresignPut", key)
	u, err := t.next.PresignPut(ctx, key, expiry)
	end(span, -1, err)
	return u, err
}

func sizeOf(info Info, err error) int64 {
	if err != nil {
		return -1
	}
	return info.Size
}
