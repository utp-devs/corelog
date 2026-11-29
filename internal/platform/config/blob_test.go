package config

import (
	"strings"
	"testing"

	"github.com/caarlos0/env/v11"
)

func validS3Blob() BlobConfig {
	return BlobConfig{
		Driver:      "s3",
		DiskRoot:    "data/blobs",
		S3Endpoint:  "http://garage:3900",
		S3Region:    "garage",
		S3Bucket:    "corelog",
		S3AccessKey: "GK0123456789abcdef01234567",
		S3SecretKey: "secret-value-not-logged",
		S3PathStyle: true,
	}
}

func TestBlobConfigDefaultsAndValidation(t *testing.T) {
	var cfg BlobConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "disk" || cfg.DiskRoot != "data/blobs" || cfg.S3Region != "garage" || !cfg.S3PathStyle {
		t.Fatalf("defaults = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
}

func TestBlobConfigFromEnvironment(t *testing.T) {
	t.Setenv("BLOB_DRIVER", "s3")
	t.Setenv("BLOB_S3_ENDPOINT", "http://garage:3900")
	t.Setenv("BLOB_S3_BUCKET", "corelog")
	t.Setenv("BLOB_S3_ACCESS_KEY", "GKkey")
	t.Setenv("BLOB_S3_SECRET_KEY", "secret")
	t.Setenv("BLOB_S3_PATH_STYLE", "false")
	var cfg BlobConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.S3PathStyle || cfg.S3SecretKey != "secret" {
		t.Fatalf("parsed = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid s3 config rejected: %v", err)
	}
}

func TestBlobConfigRejectsInvalidDrivers(t *testing.T) {
	cfg := BlobConfig{Driver: "ftp", DiskRoot: "x"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown driver accepted")
	}
	cfg = BlobConfig{Driver: "disk"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("disk driver without a root accepted")
	}
	if err := (BlobConfig{Driver: "memory"}).Validate(); err != nil {
		t.Fatalf("memory driver rejected: %v", err)
	}
}

func TestBlobConfigValidatesS3(t *testing.T) {
	if err := validS3Blob().Validate(); err != nil {
		t.Fatalf("valid s3 config rejected: %v", err)
	}
	cases := map[string]func(c *BlobConfig){
		"endpoint without scheme": func(c *BlobConfig) { c.S3Endpoint = "garage:3900" },
		"endpoint with path":      func(c *BlobConfig) { c.S3Endpoint = "http://garage:3900/api" },
		"endpoint scheme":         func(c *BlobConfig) { c.S3Endpoint = "ftp://garage:3900" },
		"bucket uppercase":        func(c *BlobConfig) { c.S3Bucket = "CoreLog" },
		"bucket too short":        func(c *BlobConfig) { c.S3Bucket = "ab" },
		"empty region":            func(c *BlobConfig) { c.S3Region = " " },
		"missing access key":      func(c *BlobConfig) { c.S3AccessKey = "" },
		"missing secret key":      func(c *BlobConfig) { c.S3SecretKey = "" },
	}
	for name, mutate := range cases {
		cfg := validS3Blob()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBlobConfigStringRedactsSecrets(t *testing.T) {
	s := validS3Blob().String()
	if strings.Contains(s, "secret-value-not-logged") || strings.Contains(s, "GK0123456789") {
		t.Fatalf("String leaks credentials: %s", s)
	}
}
