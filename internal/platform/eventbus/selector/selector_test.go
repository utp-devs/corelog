package selector_test

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/eventbus/selector"
)

func TestOpenMemoryAndRejectsUnknown(t *testing.T) {
	for _, driver := range []string{"", "memory"} {
		b, err := selector.Open(driver, selector.Settings{})
		if err != nil || b == nil {
			t.Fatalf("Open(%q) = %v, %v", driver, b, err)
		}
		_ = b.Close()
	}
	if _, err := selector.Open("postgres", selector.Settings{}); err == nil {
		t.Fatal("postgres without a database accepted")
	}
	if _, err := selector.Open("nats", selector.Settings{}); err == nil {
		t.Fatal("unknown driver accepted")
	}
}
