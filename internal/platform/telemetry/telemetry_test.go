package telemetry

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSetupDisabledIsNoop(t *testing.T) {
	before := otel.GetTracerProvider()
	shutdown, err := Setup(context.Background(), Config{Enabled: false}, nil)
	if err != nil || shutdown == nil {
		t.Fatalf("Setup disabled: err=%v", err)
	}
	if otel.GetTracerProvider() != before {
		t.Fatal("disabled setup must not replace the global provider")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, span := StartSpan(context.Background(), "x")
	span.End()
	if span.SpanContext().IsValid() || ctx == nil {
		t.Fatal("expected a no-op span")
	}
	Counter("c", "d").Add(ctx, 1)
}

func TestSetupEnabledRequiresEndpoint(t *testing.T) {
	if _, err := Setup(context.Background(), Config{Enabled: true}, nil); err == nil {
		t.Fatal("expected an error without endpoint")
	}
}

func TestInstallResourceAndShutdown(t *testing.T) {
	prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	})
	exp := tracetest.NewInMemoryExporter()
	reader := sdkmetric.NewManualReader()
	shutdown, err := install(Config{ServiceName: "svc", Version: "1.2.3", Environment: "test", SampleRatio: 1}, nil,
		sdktrace.WithSyncer(exp), reader)
	if err != nil {
		t.Fatal(err)
	}
	_, span := StartSpan(context.Background(), "job.run", attribute.String("job", "digest"))
	span.End()
	spans := exp.GetSpans()
	if len(spans) != 1 || spans[0].Name != "job.run" {
		t.Fatalf("unexpected spans: %v", spans)
	}
	res := map[string]string{}
	for _, kv := range spans[0].Resource.Attributes() {
		res[string(kv.Key)] = kv.Value.String()
	}
	if res["service.name"] != "svc" || res["service.version"] != "1.2.3" || res["deployment.environment"] != "test" {
		t.Fatalf("resource attributes: %v", res)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == "go.goroutine.count" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("runtime metrics were not registered")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRegisterDBStats(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	err := registerDBStats(mp.Meter("t"), func() sql.DBStats {
		return sql.DBStats{OpenConnections: 5, InUse: 2, Idle: 3, WaitCount: 7}
	})
	if err != nil {
		t.Fatal(err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		g := m.Data.(metricdata.Gauge[int64])
		got[m.Name] = g.DataPoints[0].Value
	}
	if got["db.client.connections.open"] != 5 || got["db.client.connections.in_use"] != 2 ||
		got["db.client.connections.idle"] != 3 || got["db.client.connections.wait_count"] != 7 {
		t.Fatalf("unexpected gauges: %v", got)
	}
}

func TestConcurrentHelpers(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, span := StartSpan(context.Background(), "x")
			Counter("c", "d").Add(ctx, 1)
			span.End()
		}()
	}
	wg.Wait()
}
