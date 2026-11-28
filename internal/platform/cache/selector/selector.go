// Package selector opens the cache adapter named by configuration.
package selector

import (
	"fmt"
	"strings"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/cache"
	"github.com/jhonsferg/corelog/internal/platform/cache/memory"
	"github.com/jhonsferg/corelog/internal/platform/cache/noop"
)

// Driver names accepted by Open.
const (
	DriverNone   = "none"
	DriverMemory = "memory"
)

// Settings are the adapter options shared by drivers that store entries.
type Settings struct {
	// Prefix names the owning service; keys are stored under it.
	Prefix string
	// MaxEntries bounds the memory driver. Zero selects its default.
	MaxEntries int
	// NegativeTTL is how long a not-found result is remembered by the memory driver.
	NegativeTTL time.Duration
}

// Open returns the adapter for driver. An empty driver means none.
func Open(driver string, s Settings) (cache.Cache, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", DriverNone:
		return noop.New(), nil
	case DriverMemory:
		return memory.New(memory.Options{Prefix: s.Prefix, MaxEntries: s.MaxEntries, NegativeTTL: s.NegativeTTL}), nil
	default:
		return nil, fmt.Errorf("cache: unknown driver %q (want none or memory)", driver)
	}
}
