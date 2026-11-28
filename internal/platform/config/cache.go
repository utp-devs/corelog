package config

import (
	"fmt"
	"strings"
	"time"
)

// CacheConfig selects the caching adapter. None is the default: every read goes to the source.
type CacheConfig struct {
	// Driver (CACHE_DRIVER) is "none" (default) or "memory". "redis" is reserved for a later adapter.
	Driver string `env:"CACHE_DRIVER" envDefault:"none"`
	// Prefix (CACHE_PREFIX) names this service in the keys, so services sharing a backend do not collide.
	Prefix string `env:"CACHE_PREFIX" envDefault:"corelog"`
	// MaxEntries (CACHE_MAX_ENTRIES) bounds the memory driver.
	MaxEntries int `env:"CACHE_MAX_ENTRIES" envDefault:"10000"`
	// NegativeTTL (CACHE_NEGATIVE_TTL) is how long a not-found result is remembered.
	NegativeTTL time.Duration `env:"CACHE_NEGATIVE_TTL" envDefault:"30s"`
}

// Validate checks the settings.
func (c CacheConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(c.Driver)) {
	case "", "none", "memory":
	default:
		return fmt.Errorf("config: CACHE_DRIVER must be none or memory, got %q", c.Driver)
	}
	if c.MaxEntries <= 0 {
		return fmt.Errorf("config: CACHE_MAX_ENTRIES must be positive")
	}
	if c.NegativeTTL < 0 {
		return fmt.Errorf("config: CACHE_NEGATIVE_TTL must not be negative")
	}
	if strings.TrimSpace(c.Prefix) == "" {
		return fmt.Errorf("config: CACHE_PREFIX must not be empty")
	}
	return nil
}
