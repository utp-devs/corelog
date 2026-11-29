package disk_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/blobstoretest"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/disk"
)

// TestConformance runs the shared contract suite against the disk adapter.
func TestConformance(t *testing.T) {
	blobstoretest.Run(t, func(t *testing.T) blobstore.Store {
		s, err := disk.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

// TestPresignReturnsSentinel checks that presigning is refused explicitly, not silently.
func TestPresignReturnsSentinel(t *testing.T) {
	s, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PresignGet(context.Background(), "a.txt", time.Minute); !errors.Is(err, blobstore.ErrPresignUnsupported) {
		t.Fatalf("PresignGet = %v", err)
	}
	if _, err := s.PresignPut(context.Background(), "a.txt", time.Minute); !errors.Is(err, blobstore.ErrPresignUnsupported) {
		t.Fatalf("PresignPut = %v", err)
	}
}

// TestRejectsEmptyRoot checks the constructor.
func TestRejectsEmptyRoot(t *testing.T) {
	if _, err := disk.New("  "); err == nil {
		t.Fatal("empty root accepted")
	}
}

// TestNoTemporaryFilesLeftAfterWrites checks that failed and successful writes clean up .tmp.
func TestNoTemporaryFilesLeftAfterWrites(t *testing.T) {
	dir := t.TempDir()
	s, err := disk.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Put(context.Background(), "x/a.txt", stringsReader("abc"), 10, blobstore.PutOptions{})
	if _, err := s.Put(context.Background(), "x/b.txt", stringsReader("abc"), 3, blobstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".tmp"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary files left: %v (%v)", entries, err)
	}
}

func stringsReader(s string) io.Reader { return strings.NewReader(s) }
