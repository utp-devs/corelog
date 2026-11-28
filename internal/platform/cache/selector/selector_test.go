package selector_test

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/cache/selector"
)

func TestOpenDrivers(t *testing.T) {
	for _, driver := range []string{"", "none", "memory", " Memory "} {
		c, err := selector.Open(driver, selector.Settings{Prefix: "svc"})
		if err != nil || c == nil {
			t.Fatalf("Open(%q) = %v, %v", driver, c, err)
		}
		_ = c.Close()
	}
	if _, err := selector.Open("redis", selector.Settings{}); err == nil {
		t.Fatal("unknown driver accepted")
	}
}
