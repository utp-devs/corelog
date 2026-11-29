package memory_test

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/blobstoretest"
	"github.com/jhonsferg/corelog/internal/platform/blobstore/memory"
)

// TestConformance runs the shared contract suite against the memory adapter.
func TestConformance(t *testing.T) {
	blobstoretest.Run(t, func(t *testing.T) blobstore.Store { return memory.New() })
}
