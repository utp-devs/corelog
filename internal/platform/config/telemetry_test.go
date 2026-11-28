package config

import "testing"

func TestTelemetryConfigValidate(t *testing.T) {
	ok := TelemetryConfig{Enabled: true, Endpoint: "http://otel:4318", ServiceName: "corelog-core", SamplerRatio: 0.1}
	cases := []struct {
		name    string
		mutate  func(c *TelemetryConfig)
		wantErr bool
	}{
		{"valid", func(c *TelemetryConfig) {}, false},
		{"disabled ignores bad values", func(c *TelemetryConfig) { c.Enabled = false; c.Endpoint = "nope"; c.SamplerRatio = 9 }, false},
		{"ratio above one", func(c *TelemetryConfig) { c.SamplerRatio = 1.5 }, true},
		{"ratio negative", func(c *TelemetryConfig) { c.SamplerRatio = -0.1 }, true},
		{"ratio bounds", func(c *TelemetryConfig) { c.SamplerRatio = 1 }, false},
		{"missing endpoint", func(c *TelemetryConfig) { c.Endpoint = "" }, true},
		{"bad scheme", func(c *TelemetryConfig) { c.Endpoint = "ftp://x:1" }, true},
		{"no host", func(c *TelemetryConfig) { c.Endpoint = "http://" }, true},
		{"empty service", func(c *TelemetryConfig) { c.ServiceName = " " }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := ok
			tc.mutate(&c)
			if err := c.Validate(); (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoadTelemetryDefaults(t *testing.T) {
	t.Setenv("TELEMETRY_ENABLED", "")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "")
	t.Setenv("OTEL_SERVICE_NAME", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Telemetry.Enabled || cfg.Telemetry.ServiceName != "corelog-core" || cfg.Telemetry.SamplerRatio != 0.1 {
		t.Fatalf("unexpected defaults: %+v", cfg.Telemetry)
	}
}
