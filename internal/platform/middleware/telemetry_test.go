package middleware

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type rig struct {
	exp    *tracetest.InMemoryExporter
	reader *sdkmetric.ManualReader
	router *chi.Mux
	logs   *bytes.Buffer
}

func newRig(register func(r chi.Router, exp *tracetest.InMemoryExporter)) *rig {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	r := chi.NewRouter()
	r.Use(Telemetry(TelemetryOptions{TracerProvider: tp, MeterProvider: mp, Propagator: propagation.TraceContext{}}))
	r.Use(RequestLogger(log))
	r.Use(Recoverer(log))
	register(r, exp)
	return &rig{exp: exp, reader: reader, router: r, logs: logs}
}

func attrs(kvs []attribute.KeyValue) map[string]string {
	m := map[string]string{}
	for _, kv := range kvs {
		m[string(kv.Key)] = kv.Value.String()
	}
	return m
}

func collect(t *testing.T, rg *rig) metricdata.ResourceMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := rg.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	return rm
}

// durationLabels lists the attribute pairs of the request duration histogram.
func durationLabels(rm metricdata.ResourceMetrics) string {
	var out []string
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if h, ok := m.Data.(metricdata.Histogram[float64]); ok {
				for _, dp := range h.DataPoints {
					for _, kv := range dp.Attributes.ToSlice() {
						out = append(out, string(kv.Key)+"="+kv.Value.String())
					}
				}
			}
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestTelemetrySpanNameAndAttributes(t *testing.T) {
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/api/v1/issues/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/issues/SECRET-ID-123?token=SECRET-QUERY", nil)
	req.Header.Set("Authorization", "Bearer SECRET-HEADER")
	rg.router.ServeHTTP(httptest.NewRecorder(), req)
	spans := rg.exp.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	s := spans[0]
	if s.Name != "GET /api/v1/issues/{id}" {
		t.Fatalf("name = %q", s.Name)
	}
	a := attrs(s.Attributes)
	if a["http.method"] != "GET" || a["http.route"] != "/api/v1/issues/{id}" || a["http.status_code"] != "418" || len(a) != 3 {
		t.Fatalf("attributes: %v", a)
	}
	if s.Status.Code == codes.Error {
		t.Fatal("4xx must not mark the span as error")
	}
	dump := s.Name + " " + rg.logs.String() + " " + durationLabels(collect(t, rg))
	for k, v := range a {
		dump += " " + k + "=" + v
	}
	for _, secret := range []string{"SECRET-ID-123", "SECRET-QUERY", "SECRET-HEADER"} {
		if strings.Contains(dump, secret) {
			t.Fatalf("%q leaked: %s", secret, dump)
		}
	}
}

func TestTelemetryServerErrorAndUnmatchedRoute(t *testing.T) {
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("kaput") })
	})
	rg.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/boom", nil))
	rg.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nope/SECRET", nil))
	spans := rg.exp.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("spans = %d", len(spans))
	}
	if spans[0].Name != "GET /boom" || spans[0].Status.Code != codes.Error || attrs(spans[0].Attributes)["http.status_code"] != "500" {
		t.Fatalf("panic span: %+v", spans[0])
	}
	if spans[1].Name != "GET unmatched" {
		t.Fatalf("unmatched span: %q", spans[1].Name)
	}
}

func TestTelemetryMetrics(t *testing.T) {
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/a/{id}", func(http.ResponseWriter, *http.Request) {})
	})
	for i := 0; i < 3; i++ {
		rg.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/a/1", nil))
	}
	rm := collect(t, rg)
	var count uint64
	var active int64 = -1
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch d := m.Data.(type) {
			case metricdata.Histogram[float64]:
				count = d.DataPoints[0].Count
			case metricdata.Sum[int64]:
				if m.Name == "http.server.active_requests" {
					active = d.DataPoints[0].Value
				}
			}
		}
	}
	if count != 3 || active != 0 {
		t.Fatalf("count=%d active=%d", count, active)
	}
	labels := durationLabels(rm)
	for _, want := range []string{"http.route=/a/{id}", "http.method=GET", "http.status_class=2xx"} {
		if !strings.Contains(labels, want) {
			t.Fatalf("labels lack %q: %s", want, labels)
		}
	}
}

func TestTelemetryStreamGetsShortSpan(t *testing.T) {
	var finishedDuringStream int
	rg := newRig(func(r chi.Router, exp *tracetest.InMemoryExporter) {
		r.Get("/api/v1/notifications/stream", func(http.ResponseWriter, *http.Request) {
			finishedDuringStream = len(exp.GetSpans())
		})
	})
	rg.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream?token=SECRET", nil))
	if finishedDuringStream != 1 {
		t.Fatalf("spans finished while the stream handler ran = %d, want 1", finishedDuringStream)
	}
	spans := rg.exp.GetSpans()
	if len(spans) != 1 || strings.Contains(spans[0].Name, "SECRET") {
		t.Fatalf("spans: %+v", spans)
	}
}

func TestTelemetryPreservesFlusher(t *testing.T) {
	flusher := false
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/f", func(w http.ResponseWriter, _ *http.Request) {
			f, ok := w.(http.Flusher)
			if !ok {
				return
			}
			flusher = true
			_, _ = w.Write([]byte("x"))
			f.Flush()
		})
	})
	rec := httptest.NewRecorder()
	rg.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f", nil))
	if !flusher || !rec.Flushed {
		t.Fatalf("flusher=%v flushed=%v", flusher, rec.Flushed)
	}
}

func TestTelemetryPreservesHijacker(t *testing.T) {
	hijacker := false
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/h", func(w http.ResponseWriter, _ *http.Request) {
			_, hijacker = w.(http.Hijacker)
		})
	})
	srv := httptest.NewServer(rg.router)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/h")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !hijacker {
		t.Fatal("http.Hijacker lost by the middleware chain")
	}
}

func TestTelemetryTraceIDsInRequestLog(t *testing.T) {
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/x", func(http.ResponseWriter, *http.Request) {})
	})
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	rg.router.ServeHTTP(httptest.NewRecorder(), req)
	out := rg.logs.String()
	if !strings.Contains(out, `"trace_id":"0af7651916cd43dd8448eb211c80319c"`) || !strings.Contains(out, `"span_id"`) {
		t.Fatalf("log lacks trace ids: %s", out)
	}
	if got := rg.exp.GetSpans()[0].Parent.TraceID().String(); got != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("incoming trace context not honored: %s", got)
	}
}

func TestTelemetryConcurrent(t *testing.T) {
	rg := newRig(func(r chi.Router, _ *tracetest.InMemoryExporter) {
		r.Get("/c/{id}", func(http.ResponseWriter, *http.Request) {})
	})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rg.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/1", nil))
		}()
	}
	wg.Wait()
	if n := len(rg.exp.GetSpans()); n != 50 {
		t.Fatalf("spans = %d", n)
	}
}
