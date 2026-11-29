package config

import (
	"fmt"
	"net/url"
	"strings"
)

// TelemetryConfig controls OpenTelemetry traces and metrics. Everything is off by default; metrics are opt-in on
// top of traces.
type TelemetryConfig struct {
	// Enabled (TELEMETRY_ENABLED) turns trace export on. When false nothing is exported.
	Enabled bool `env:"TELEMETRY_ENABLED" envDefault:"false"`
	// MetricsEnabled (TELEMETRY_METRICS_ENABLED) also exports metrics. It has no effect while Enabled is false.
	MetricsEnabled bool `env:"TELEMETRY_METRICS_ENABLED" envDefault:"false"`
	// MetricsExporter (OTEL_METRICS_EXPORTER) is the standard switch: "otlp" exports metrics, "none" does not, and
	// an empty value defers to MetricsEnabled.
	MetricsExporter string `env:"OTEL_METRICS_EXPORTER"`
	// Endpoint (OTEL_EXPORTER_OTLP_ENDPOINT) is the OTLP/HTTP collector base URL, for example http://otel:4318.
	Endpoint string `env:"OTEL_EXPORTER_OTLP_ENDPOINT"`
	// ServiceName (OTEL_SERVICE_NAME) names this service in every span and metric.
	ServiceName string `env:"OTEL_SERVICE_NAME" envDefault:"corelog-core"`
	// SamplerRatio (OTEL_TRACES_SAMPLER_ARG) is the fraction of new traces that are recorded (0 to 1).
	SamplerRatio float64 `env:"OTEL_TRACES_SAMPLER_ARG" envDefault:"0.1"`
}

// MetricsOn reports whether metrics are exported. It requires Enabled. A set OTEL_METRICS_EXPORTER ("otlp" or
// "none") wins over TELEMETRY_METRICS_ENABLED.
func (t TelemetryConfig) MetricsOn() bool {
	if !t.Enabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(t.MetricsExporter)) {
	case "otlp":
		return true
	case "none":
		return false
	}
	return t.MetricsEnabled
}

// Validate checks the settings. Disabled telemetry is always valid.
func (t TelemetryConfig) Validate() error {
	if !t.Enabled {
		return nil
	}
	if t.SamplerRatio < 0 || t.SamplerRatio > 1 {
		return fmt.Errorf("config: OTEL_TRACES_SAMPLER_ARG must be between 0 and 1, got %v", t.SamplerRatio)
	}
	if strings.TrimSpace(t.ServiceName) == "" {
		return fmt.Errorf("config: OTEL_SERVICE_NAME must not be empty when telemetry is enabled")
	}
	switch strings.ToLower(strings.TrimSpace(t.MetricsExporter)) {
	case "", "otlp", "none":
	default:
		return fmt.Errorf("config: OTEL_METRICS_EXPORTER must be otlp or none, got %q", t.MetricsExporter)
	}
	u, err := url.Parse(strings.TrimSpace(t.Endpoint))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("config: OTEL_EXPORTER_OTLP_ENDPOINT must be an http(s) URL when telemetry is enabled")
	}
	return nil
}
