package blobstore_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/memory"
)

const secretKey = "tenant-42/private/contract.pdf"

func newTracedStore(t *testing.T) (blobstore.Store, *tracetest.SpanRecorder) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return blobstore.WithTracing(memory.New(), "memory", tp.Tracer("test")), rec
}

func attrs(span sdktrace.ReadOnlySpan) map[string]string {
	out := make(map[string]string)
	for _, kv := range span.Attributes() {
		out[string(kv.Key)] = kv.Value.String()
	}
	return out
}

func TestTracingRecordsOneSpanPerOperation(t *testing.T) {
	ctx := context.Background()
	store, rec := newTracedStore(t)
	if _, err := store.Put(ctx, secretKey, strings.NewReader("abc"), 3, blobstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	spans := rec.Ended()
	if len(spans) != 1 || spans[0].Name() != "blobstore.Put" {
		t.Fatalf("spans = %v", names(spans))
	}
	a := attrs(spans[0])
	if a["blobstore.backend"] != "memory" || a["blobstore.operation"] != "Put" || a["blobstore.size_bytes"] != "3" || a["blobstore.result"] != "ok" {
		t.Fatalf("attributes = %v", a)
	}
}

func TestTracingNeverRecordsKeyOrURL(t *testing.T) {
	ctx := context.Background()
	store, rec := newTracedStore(t)
	_, _ = store.Put(ctx, secretKey, strings.NewReader("abc"), 3, blobstore.PutOptions{})
	url, err := store.PresignGet(ctx, secretKey, time.Minute)
	if !errors.Is(err, blobstore.ErrPresignUnsupported) {
		t.Fatalf("PresignGet = %q, %v", url, err)
	}
	_, _, _ = store.Get(ctx, "tenant-42/missing.pdf")
	for _, span := range rec.Ended() {
		for k, v := range attrs(span) {
			if strings.Contains(v, "tenant-42") || strings.Contains(k, "tenant-42") {
				t.Fatalf("span %s leaks the key in %s=%s", span.Name(), k, v)
			}
		}
		for _, ev := range span.Events() {
			for _, kv := range ev.Attributes {
				if strings.Contains(kv.Value.String(), "tenant-42") {
					t.Fatalf("span event leaks the key: %s", kv.Value.String())
				}
			}
		}
	}
}

func TestTracingRecordsErrorClass(t *testing.T) {
	ctx := context.Background()
	store, rec := newTracedStore(t)
	_, _, err := store.Get(ctx, secretKey)
	if !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("Get = %v", err)
	}
	span := rec.Ended()[0]
	if attrs(span)["blobstore.result"] != "not_found" || span.Status().Code.String() != "Error" {
		t.Fatalf("span result = %v status = %v", attrs(span), span.Status())
	}
	if len(span.Events()) == 0 {
		t.Fatal("error not recorded on the span")
	}
}

func TestTracingPassesThroughResults(t *testing.T) {
	ctx := context.Background()
	store, _ := newTracedStore(t)
	if _, err := store.Put(ctx, "a/b.txt", strings.NewReader("hi"), 2, blobstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	rc, info, err := store.Get(ctx, "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	data, _ := io.ReadAll(rc)
	if string(data) != "hi" || info.Size != 2 {
		t.Fatalf("content %q info %+v", data, info)
	}
}

func names(spans []sdktrace.ReadOnlySpan) []string {
	var out []string
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}
