package selector_test

import (
	"testing"

	"go.opentelemetry.io/otel/trace/noop"

	"github.com/jhonsferg/corelog/internal/platform/blobstore/selector"
	"github.com/jhonsferg/corelog/internal/platform/config"
)

func TestFromConfigOpensEveryDriver(t *testing.T) {
	tracer := noop.NewTracerProvider().Tracer("test")
	cases := map[string]config.BlobConfig{
		"disk":   {Driver: "disk", DiskRoot: t.TempDir()},
		"memory": {Driver: "memory"},
	}
	for name, cfg := range cases {
		store, err := selector.FromConfig(cfg, tracer)
		if err != nil || store == nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestFromConfigRejectsInvalidS3WithoutConnecting(t *testing.T) {
	cfg := config.BlobConfig{Driver: "s3", S3Endpoint: "http://127.0.0.1:1", S3Region: "garage", S3Bucket: "corelog", S3AccessKey: "k"}
	if _, err := selector.FromConfig(cfg, noop.NewTracerProvider().Tracer("test")); err == nil {
		t.Fatal("s3 config without secret key accepted")
	}
}

func TestFromConfigBuildsS3Client(t *testing.T) {
	cfg := config.BlobConfig{Driver: "s3", S3Endpoint: "http://127.0.0.1:1", S3Region: "garage", S3Bucket: "corelog", S3AccessKey: "k", S3SecretKey: "s", S3PathStyle: true}
	store, err := selector.FromConfig(cfg, noop.NewTracerProvider().Tracer("test"))
	if err != nil || store == nil {
		t.Fatalf("s3 client not built: %v", err)
	}
}
