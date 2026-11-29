package s3_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/disk"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/s3"
)

// TestLatency measures Put and Get latency of the S3 adapter against the disk adapter, for 4 KB
// and 5 MB objects, 500 sequential operations each. It runs only when CORELOG_TEST_S3_LATENCY=1
// and the CORELOG_TEST_S3_* variables of TestConformance are set. Run it with -v to see the figures.
func TestLatency(t *testing.T) {
	if os.Getenv("CORELOG_TEST_S3_LATENCY") != "1" {
		t.Skip("set CORELOG_TEST_S3_LATENCY=1 (and the CORELOG_TEST_S3_* variables) to run the latency measurement")
	}
	store, err := s3.New(s3.Config{
		Endpoint:  os.Getenv("CORELOG_TEST_S3_ENDPOINT"),
		Region:    "garage",
		Bucket:    os.Getenv("CORELOG_TEST_S3_BUCKET"),
		AccessKey: os.Getenv("CORELOG_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("CORELOG_TEST_S3_SECRET_KEY"),
		PathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backends := []struct {
		name  string
		store blobstore.Store
	}{{"s3", store}, {"disk", local}}
	for _, size := range []int{4 << 10, 5 << 20} {
		for _, b := range backends {
			puts, gets := measure(t, b.store, size, 500)
			t.Logf("%-4s %8d B  Put p50=%-12v p99=%-12v  Get p50=%-12v p99=%-12v", b.name, size,
				percentile(puts, 50), percentile(puts, 99), percentile(gets, 50), percentile(gets, 99))
		}
	}
}

// measure runs n sequential Put and Get operations of size bytes and returns their durations.
func measure(t *testing.T, store blobstore.Store, size, n int) (puts, gets []time.Duration) {
	t.Helper()
	ctx := context.Background()
	payload := bytes.Repeat([]byte("x"), size)
	prefix := fmt.Sprintf("bench-%d/", time.Now().UnixNano())
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("%s%d-%d", prefix, size, i)
		start := time.Now()
		if _, err := store.Put(ctx, key, bytes.NewReader(payload), int64(size), blobstore.PutOptions{}); err != nil {
			t.Fatalf("Put: %v", err)
		}
		puts = append(puts, time.Since(start))

		start = time.Now()
		rc, _, err := store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			t.Fatalf("read: %v", err)
		}
		_ = rc.Close()
		gets = append(gets, time.Since(start))
		_ = store.Delete(ctx, key)
	}
	return puts, gets
}

func percentile(d []time.Duration, p int) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	idx := (len(s)*p+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	return s[idx]
}
