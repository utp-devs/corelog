// Package telemetry sets up OpenTelemetry tracing and, when opted in, metrics over OTLP/HTTP, and offers small
// helpers for the HTTP layer and the background workers. Nothing is exported (and nothing is installed) unless it
// is enabled. Traces are the default; metrics need TELEMETRY_METRICS_ENABLED=true (or OTEL_METRICS_EXPORTER=otlp).
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/jhonsferg/corelog/internal/platform/config"
)

// InstrumentationName is the scope name of the tracer and meter of the application.
const InstrumentationName = "github.com/jhonsferg/corelog"

// Version is the service version reported in the resource. Set it at build time with
// -ldflags "-X github.com/jhonsferg/corelog/internal/platform/telemetry.Version=1.2.3".
var Version = "dev"

// Config is the runtime configuration of Setup.
type Config struct {
	Enabled bool
	// MetricsEnabled also exports metrics (runtime, database pool and HTTP instruments). When false only traces are
	// exported and the meter provider is a no-op one.
	MetricsEnabled bool
	Endpoint       string
	ServiceName    string
	Version        string
	Environment    string
	// SampleRatio is the fraction of new traces recorded (0 to 1). Incoming sampled traces are always honored.
	SampleRatio float64
}

// FromConfig builds the runtime configuration from the loaded settings and the server environment name.
func FromConfig(c config.TelemetryConfig, environment string) Config {
	return Config{
		Enabled:        c.Enabled,
		MetricsEnabled: c.MetricsOn(),
		Endpoint:       c.Endpoint,
		ServiceName:    c.ServiceName,
		Version:        Version,
		Environment:    environment,
		SampleRatio:    c.SamplerRatio,
	}
}

func noopShutdown(context.Context) error { return nil }

// Setup installs the global tracer provider, meter provider and W3C trace context propagator, and returns the
// function that flushes and stops them. When cfg.Enabled is false it installs nothing and returns a no-op shutdown.
// When cfg.MetricsEnabled is false it creates no metric exporter at all: the meter provider is a no-op one, so
// Meter and Counter keep working and nothing is sent to the metrics endpoint.
func Setup(ctx context.Context, cfg Config, log *slog.Logger) (func(context.Context) error, error) {
	if !cfg.Enabled {
		return noopShutdown, nil
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, errors.New("telemetry: endpoint is required when telemetry is enabled")
	}
	// WithEndpointURL uses the URL as given for every signal, so the signal paths are derived from the base URL.
	base := strings.TrimRight(cfg.Endpoint, "/")

	traceExp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(base+"/v1/traces"))
	if err != nil {
		return nil, fmt.Errorf("telemetry: trace exporter: %w", err)
	}
	if !cfg.MetricsEnabled {
		return install(cfg, log, sdktrace.WithBatcher(traceExp), nil)
	}
	metricExp, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(base+"/v1/metrics"))
	if err != nil {
		_ = traceExp.Shutdown(ctx)
		return nil, fmt.Errorf("telemetry: metric exporter: %w", err)
	}
	return install(cfg, log, sdktrace.WithBatcher(traceExp), sdkmetric.NewPeriodicReader(metricExp))
}

// install builds the providers around the given span processor option and metric reader and makes them global.
// A nil reader leaves metrics off: the meter provider is a no-op one and no runtime instrumentation is started.
func install(cfg Config, log *slog.Logger, spanProc sdktrace.TracerProviderOption, reader sdkmetric.Reader) (func(context.Context) error, error) {
	version := cfg.Version
	if version == "" {
		version = Version
	}
	res, err := resource.Merge(resource.Empty(), resource.NewSchemaless(
		semconv.ServiceName(cfg.ServiceName),
		semconv.ServiceVersion(version),
		attribute.String("deployment.environment", cfg.Environment),
	))
	if err != nil {
		return nil, fmt.Errorf("telemetry: resource: %w", err)
	}
	tp := sdktrace.NewTracerProvider(
		spanProc,
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))),
	)
	var mp *sdkmetric.MeterProvider
	var meters metric.MeterProvider = noop.NewMeterProvider()
	if reader != nil {
		mp = sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader))
		meters = mp
	}

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(meters)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if log != nil {
		otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { log.Warn("telemetry error", "error", err.Error()) }))
	}
	if mp != nil {
		if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
			_ = tp.Shutdown(context.Background())
			_ = mp.Shutdown(context.Background())
			return nil, fmt.Errorf("telemetry: runtime metrics: %w", err)
		}
	}
	return func(ctx context.Context) error {
		if mp == nil {
			return tp.Shutdown(ctx)
		}
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

// Tracer is the application tracer of the current global provider (a no-op one while telemetry is disabled).
func Tracer() trace.Tracer { return otel.GetTracerProvider().Tracer(InstrumentationName) }

// Meter is the application meter of the current global provider (a no-op one while telemetry is disabled). Use
// it to create counters, for example the number of outbox rows processed.
func Meter() metric.Meter { return otel.GetMeterProvider().Meter(InstrumentationName) }

// StartSpan starts an internal span for a job, dispatcher or any background unit of work. The caller must call
// span.End(), and may call span.RecordError(err) and span.SetStatus. Never put user content in the attributes.
func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return Tracer().Start(ctx, name, trace.WithAttributes(attrs...))
}

// Counter returns a monotonic counter of the application meter. It never fails: on error it returns a no-op one.
func Counter(name, description string) metric.Int64Counter {
	c, err := Meter().Int64Counter(name, metric.WithDescription(description))
	if err != nil {
		c, _ = noop.NewMeterProvider().Meter(InstrumentationName).Int64Counter(name)
	}
	return c
}
