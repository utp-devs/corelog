package config

import (
	"fmt"
	"strings"
)

// EventBusConfig selects the messaging adapter. Memory is the default and needs no infrastructure.
type EventBusConfig struct {
	// Driver (EVENTBUS_DRIVER) is "memory" (default) or "postgres". "nats" is reserved for a later adapter.
	Driver string `env:"EVENTBUS_DRIVER" envDefault:"memory"`
}

// Validate checks the selected driver is one this build provides.
func (e EventBusConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(e.Driver)) {
	case "", "memory", "postgres":
		return nil
	default:
		return fmt.Errorf("config: EVENTBUS_DRIVER must be memory or postgres, got %q", e.Driver)
	}
}
