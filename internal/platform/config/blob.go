package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// BlobConfig selects the object storage adapter. Disk is the default and needs no infrastructure.
// Secrets (BLOB_S3_ACCESS_KEY, BLOB_S3_SECRET_KEY) are read from the environment only and are
// never printed: String redacts them.
type BlobConfig struct {
	// Driver (BLOB_DRIVER) is "disk" (default), "s3" or "memory".
	Driver string `env:"BLOB_DRIVER" envDefault:"disk"`
	// DiskRoot (BLOB_DISK_ROOT) is the directory of the disk driver.
	DiskRoot string `env:"BLOB_DISK_ROOT" envDefault:"data/blobs"`
	// S3Endpoint (BLOB_S3_ENDPOINT) is the base URL of the S3 service, for example http://garage:3900.
	S3Endpoint string `env:"BLOB_S3_ENDPOINT"`
	// S3Region (BLOB_S3_REGION) is the signing region. Garage uses "garage" by default.
	S3Region string `env:"BLOB_S3_REGION" envDefault:"garage"`
	// S3Bucket (BLOB_S3_BUCKET) is the existing bucket.
	S3Bucket string `env:"BLOB_S3_BUCKET"`
	// S3AccessKey (BLOB_S3_ACCESS_KEY) is the access key ID.
	S3AccessKey string `env:"BLOB_S3_ACCESS_KEY"`
	// S3SecretKey (BLOB_S3_SECRET_KEY) is the secret access key.
	S3SecretKey string `env:"BLOB_S3_SECRET_KEY"`
	// S3PathStyle (BLOB_S3_PATH_STYLE) selects http://endpoint/bucket/key addressing (default true).
	S3PathStyle bool `env:"BLOB_S3_PATH_STYLE" envDefault:"true"`
}

var s3BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// Validate checks the selected driver and, for s3, its settings.
func (b BlobConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(b.Driver)) {
	case "", "disk":
		if strings.TrimSpace(b.DiskRoot) == "" {
			return fmt.Errorf("config: BLOB_DISK_ROOT must not be empty")
		}
		return nil
	case "memory":
		return nil
	case "s3":
		return b.validateS3()
	default:
		return fmt.Errorf("config: BLOB_DRIVER must be disk, s3 or memory, got %q", b.Driver)
	}
}

func (b BlobConfig) validateS3() error {
	u, err := url.Parse(b.S3Endpoint)
	if err != nil || u.Host == "" {
		return fmt.Errorf("config: BLOB_S3_ENDPOINT must be a URL such as http://garage:3900")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: BLOB_S3_ENDPOINT scheme must be http or https")
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("config: BLOB_S3_ENDPOINT must not contain a path")
	}
	if !s3BucketPattern.MatchString(b.S3Bucket) {
		return fmt.Errorf("config: BLOB_S3_BUCKET must be 3 to 63 lowercase letters, digits, dots or hyphens")
	}
	if strings.TrimSpace(b.S3Region) == "" {
		return fmt.Errorf("config: BLOB_S3_REGION must not be empty")
	}
	if b.S3AccessKey == "" || b.S3SecretKey == "" {
		return fmt.Errorf("config: BLOB_S3_ACCESS_KEY and BLOB_S3_SECRET_KEY are required for the s3 driver")
	}
	return nil
}

// String describes the configuration without the secret key.
func (b BlobConfig) String() string {
	return fmt.Sprintf("BlobConfig{Driver:%s DiskRoot:%s S3Endpoint:%s S3Region:%s S3Bucket:%s S3PathStyle:%t credentials:redacted}",
		b.Driver, b.DiskRoot, b.S3Endpoint, b.S3Region, b.S3Bucket, b.S3PathStyle)
}
