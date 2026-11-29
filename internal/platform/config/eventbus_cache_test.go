package config

import (
	"testing"
	"time"

	"github.com/caarlos0/env/v11"
)

func TestEventBusConfigDefaultsAndValidation(t *testing.T) {
	var cfg EventBusConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "memory" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	cfg.Driver = "kafka"
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown driver accepted")
	}
}

func TestCacheConfigDefaultsAndValidation(t *testing.T) {
	var cfg CacheConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "none" || cfg.Prefix != "corelog" || cfg.MaxEntries != 10000 || cfg.NegativeTTL != 30*time.Second {
		t.Fatalf("defaults = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	cfg.Driver = "redis"
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown driver accepted")
	}
}

func TestCacheConfigReadsEnvironment(t *testing.T) {
	t.Setenv("CACHE_DRIVER", "memory")
	t.Setenv("CACHE_MAX_ENTRIES", "50")
	var cfg CacheConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "memory" || cfg.MaxEntries != 50 {
		t.Fatalf("env not applied: %+v", cfg)
	}
}
