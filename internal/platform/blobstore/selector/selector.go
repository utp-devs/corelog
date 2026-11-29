// Package selector builds the blobstore adapter named by configuration (BLOB_DRIVER) and wraps it
// with tracing. It is the only place that knows every adapter; consumers receive a blobstore.Store.
package selector

import (
	"fmt"

	"go.opentelemetry.io/otel/trace"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/disk"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/memory"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/s3"
	"github.com/jhonsferg/corelog/internal/platform/config"
)

// FromConfig validates cfg, opens the selected adapter and wraps it with blobstore.WithTracing
// using tracer. Pass telemetry.Tracer() from the composition root.
func FromConfig(cfg config.BlobConfig, tracer trace.Tracer) (blobstore.Store, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	store, backend, err := open(cfg)
	if err != nil {
		return nil, fmt.Errorf("blobstore: %w", err)
	}
	return blobstore.WithTracing(store, backend, tracer), nil
}

func open(cfg config.BlobConfig) (blobstore.Store, string, error) {
	switch cfg.Driver {
	case "memory":
		return memory.New(), "memory", nil
	case "s3":
		store, err := s3.New(s3.Config{
			Endpoint:  cfg.S3Endpoint,
			Region:    cfg.S3Region,
			Bucket:    cfg.S3Bucket,
			AccessKey: cfg.S3AccessKey,
			SecretKey: cfg.S3SecretKey,
			PathStyle: cfg.S3PathStyle,
		})
		return store, "s3", err
	default:
		store, err := disk.New(cfg.DiskRoot)
		return store, "disk", err
	}
}
