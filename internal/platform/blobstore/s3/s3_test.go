package s3_test

import (
	"os"
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/blobstoretest"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/s3"
)

// TestConformance runs the shared contract suite against a live S3 service. It is skipped unless
// CORELOG_TEST_S3_ENDPOINT, CORELOG_TEST_S3_ACCESS_KEY, CORELOG_TEST_S3_SECRET_KEY and
// CORELOG_TEST_S3_BUCKET are set. CORELOG_TEST_S3_REGION defaults to "garage".
// The bucket must exist; every scenario writes under its own random key prefix.
func TestConformance(t *testing.T) {
	endpoint := os.Getenv("CORELOG_TEST_S3_ENDPOINT")
	access := os.Getenv("CORELOG_TEST_S3_ACCESS_KEY")
	secret := os.Getenv("CORELOG_TEST_S3_SECRET_KEY")
	bucket := os.Getenv("CORELOG_TEST_S3_BUCKET")
	if endpoint == "" || access == "" || secret == "" || bucket == "" {
		t.Skip("set CORELOG_TEST_S3_ENDPOINT, CORELOG_TEST_S3_ACCESS_KEY, CORELOG_TEST_S3_SECRET_KEY and CORELOG_TEST_S3_BUCKET to run the S3 conformance suite")
	}
	region := os.Getenv("CORELOG_TEST_S3_REGION")
	if region == "" {
		region = "garage"
	}
	blobstoretest.Run(t, func(t *testing.T) blobstore.Store {
		store, err := s3.New(s3.Config{
			Endpoint:  endpoint,
			Region:    region,
			Bucket:    bucket,
			AccessKey: access,
			SecretKey: secret,
			PathStyle: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return store
	})
}
