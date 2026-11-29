package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// saveGlobals restores the global providers after a test that installs its own.
func saveGlobals(t *testing.T) {
	t.Helper()
	prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	})
}

func TestInstallMetricsDisabledSpansOnly(t *testing.T) {
	saveGlobals(t)
	exp := tracetest.NewInMemoryExporter()
	shutdown, err := install(Config{ServiceName: "svc", SampleRatio: 1}, nil, sdktrace.WithSyncer(exp), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, span := StartSpan(context.Background(), "job.run", attribute.String("job", "digest"))
	span.End()
	if got := exp.GetSpans(); len(got) != 1 || got[0].Name != "job.run" {
		t.Fatalf("expected one span, got %v", got)
	}
	if _, ok := otel.GetMeterProvider().(noop.MeterProvider); !ok {
		t.Fatalf("metrics off must install a no-op meter provider, got %T", otel.GetMeterProvider())
	}
	Counter("test.counter", "test").Add(context.Background(), 1)
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// otlpRecorder is an OTLP/HTTP collector stand-in that records the signal paths it receives.
type otlpRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (o *otlpRecorder) handler(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	o.paths = append(o.paths, r.URL.Path)
	o.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (o *otlpRecorder) seen() map[string]int {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := map[string]int{}
	for _, p := range o.paths {
		out[p]++
	}
	return out
}

func exportSpanThrough(t *testing.T, metricsEnabled bool) map[string]int {
	t.Helper()
	saveGlobals(t)
	rec := &otlpRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(rec.handler))
	t.Cleanup(srv.Close)

	shutdown, err := Setup(context.Background(), Config{
		Enabled: true, MetricsEnabled: metricsEnabled, Endpoint: srv.URL, ServiceName: "svc", SampleRatio: 1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, span := StartSpan(context.Background(), "job.run")
	span.End()
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	return rec.seen()
}

func TestSetupMetricsDisabledNeverDialsMetricsEndpoint(t *testing.T) {
	seen := exportSpanThrough(t, false)
	if seen["/v1/traces"] == 0 {
		t.Fatalf("expected the span to be exported to /v1/traces, requests: %v", seen)
	}
	if seen["/v1/metrics"] != 0 {
		t.Fatalf("metrics endpoint must not be requested while metrics are disabled, requests: %v", seen)
	}
}

func TestSetupMetricsEnabledExportsMetrics(t *testing.T) {
	seen := exportSpanThrough(t, true)
	if seen["/v1/traces"] == 0 || seen["/v1/metrics"] == 0 {
		t.Fatalf("with metrics enabled both signals must be exported on flush, requests: %v", seen)
	}
}
