package config

import (
	"os"
	"testing"
)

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

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

func TestLoadTelemetryMetricsDefaultOff(t *testing.T) {
	unsetEnv(t, "TELEMETRY_ENABLED")
	unsetEnv(t, "TELEMETRY_METRICS_ENABLED")
	unsetEnv(t, "OTEL_METRICS_EXPORTER")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Telemetry.MetricsEnabled || cfg.Telemetry.MetricsExporter != "" || cfg.Telemetry.MetricsOn() {
		t.Fatalf("metrics must be opt-in: %+v", cfg.Telemetry)
	}
}

func TestLoadTelemetryMetricsParsing(t *testing.T) {
	t.Setenv("TELEMETRY_METRICS_ENABLED", "true")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Telemetry.MetricsEnabled || cfg.Telemetry.MetricsExporter != "none" {
		t.Fatalf("unexpected parsing: %+v", cfg.Telemetry)
	}
}

func TestTelemetryMetricsOn(t *testing.T) {
	cases := []struct {
		name string
		c    TelemetryConfig
		want bool
	}{
		{"traces only by default", TelemetryConfig{Enabled: true}, false},
		{"metrics flag", TelemetryConfig{Enabled: true, MetricsEnabled: true}, true},
		{"metrics flag ignored while telemetry is off", TelemetryConfig{MetricsEnabled: true}, false},
		{"exporter otlp enables", TelemetryConfig{Enabled: true, MetricsExporter: "otlp"}, true},
		{"exporter otlp enables without flag", TelemetryConfig{Enabled: true, MetricsEnabled: false, MetricsExporter: " OTLP "}, true},
		{"exporter none wins over flag", TelemetryConfig{Enabled: true, MetricsEnabled: true, MetricsExporter: "none"}, false},
		{"exporter otlp ignored while telemetry is off", TelemetryConfig{MetricsExporter: "otlp"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.MetricsOn(); got != tc.want {
				t.Fatalf("MetricsOn() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTelemetryValidateMetricsExporter(t *testing.T) {
	ok := TelemetryConfig{Enabled: true, Endpoint: "http://otel:4318", ServiceName: "corelog-core", SamplerRatio: 0.1}
	bad := ok
	bad.MetricsExporter = "prometheus"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected an error for an unsupported OTEL_METRICS_EXPORTER")
	}
	for _, v := range []string{"", "otlp", "none"} {
		c := ok
		c.MetricsExporter = v
		if err := c.Validate(); err != nil {
			t.Fatalf("exporter %q: %v", v, err)
		}
	}
}
