package config

import (
	"strings"
	"testing"
	"time"

	"github.com/caarlos0/env/v11"
)

func TestEventBusNATSDefaultsAndValidation(t *testing.T) {
	var cfg EventBusConfig
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.NATSURL != "nats://localhost:4222" || cfg.NATSStream != "COREDOMAIN" ||
		cfg.NATSDuplicateWindow != 2*time.Minute || cfg.NATSConnectTimeout != 5*time.Second {
		t.Fatalf("nats defaults = %+v", cfg)
	}
	cfg.Driver = "nats"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("nats defaults invalid: %v", err)
	}
	bad := map[string]func(c *EventBusConfig){
		"url without host": func(c *EventBusConfig) { c.NATSURL = "nats://" },
		"http scheme":      func(c *EventBusConfig) { c.NATSURL = "http://localhost:4222" },
		"stream with dot":  func(c *EventBusConfig) { c.NATSStream = "core.domain" },
		"zero window":      func(c *EventBusConfig) { c.NATSDuplicateWindow = 0 },
		"zero timeout":     func(c *EventBusConfig) { c.NATSConnectTimeout = 0 },
		"token and user":   func(c *EventBusConfig) { c.NATSToken = "t"; c.NATSUser = "u"; c.NATSPassword = "p" },
		"user no password": func(c *EventBusConfig) { c.NATSUser = "u" },
	}
	for name, mutate := range bad {
		c := cfg
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEventBusStringRedactsCredentials(t *testing.T) {
	cfg := EventBusConfig{Driver: "nats", NATSUser: "svc", NATSPassword: "s3cret-value", NATSToken: "tok-value"}
	if s := cfg.String(); strings.Contains(s, "s3cret-value") || strings.Contains(s, "tok-value") || strings.Contains(s, "svc") {
		t.Fatalf("credentials leaked: %s", s)
	}
}
