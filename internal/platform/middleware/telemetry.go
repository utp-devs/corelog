package middleware

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/jhonsferg/corelog/internal/platform/telemetry"
)

// TelemetryOptions overrides the providers of Telemetry; the zero value uses the global ones.
type TelemetryOptions struct {
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
	Propagator     propagation.TextMapPropagator
}

// unmatchedRoute names the requests no route matched, so unknown paths never become metric or span labels.
const unmatchedRoute = "unmatched"

// Telemetry creates a server span and records request metrics per request. Spans are named "METHOD route-pattern"
// and carry http.method, http.route and http.status_code only: the raw path, the query string, the headers and
// the bodies are never recorded. The live notification stream is excluded from metrics and gets a short span
// that ends at once, so no span stays open for hours. It must run before RequestLogger and Recoverer.
func Telemetry(opts TelemetryOptions) func(http.Handler) http.Handler {
	if opts.TracerProvider == nil {
		opts.TracerProvider = otel.GetTracerProvider()
	}
	if opts.MeterProvider == nil {
		opts.MeterProvider = otel.GetMeterProvider()
	}
	if opts.Propagator == nil {
		opts.Propagator = otel.GetTextMapPropagator()
	}
	tracer := opts.TracerProvider.Tracer(telemetry.InstrumentationName)
	// With metrics off (the no-op meter provider) the instruments are not created and the request path skips them,
	// so no attribute sets are built per request. Spans are recorded either way.
	_, metricsOff := opts.MeterProvider.(noop.MeterProvider)
	var duration metric.Float64Histogram
	var inFlight metric.Int64UpDownCounter
	if !metricsOff {
		meter := opts.MeterProvider.Meter(telemetry.InstrumentationName)
		duration, _ = meter.Float64Histogram("http.server.request.duration",
			metric.WithUnit("s"), metric.WithDescription("Duration of the HTTP requests by route pattern, method and status class."))
		inFlight, _ = meter.Int64UpDownCounter("http.server.active_requests",
			metric.WithDescription("HTTP requests being served."))
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/health" || r.URL.Path == "/ready" {
				next.ServeHTTP(w, r)
				return
			}
			ctx := opts.Propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			if isStream(r) {
				ctx, span := tracer.Start(ctx, r.Method+" "+"notifications/stream", trace.WithSpanKind(trace.SpanKindServer),
					trace.WithAttributes(attribute.String("http.method", r.Method), attribute.String("http.route", "stream")))
				span.End()
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			ctx, span := tracer.Start(ctx, r.Method, trace.WithSpanKind(trace.SpanKindServer))
			methodAttr := attribute.String("http.method", r.Method)
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			began := time.Now()
			if !metricsOff {
				inFlight.Add(ctx, 1, metric.WithAttributes(methodAttr))
			}
			defer func() {
				route := routePattern(r)
				if route == "" {
					route = unmatchedRoute
				}
				status := ww.Status()
				if status == 0 {
					status = http.StatusOK
				}
				span.SetName(r.Method + " " + route)
				span.SetAttributes(methodAttr, attribute.String("http.route", route), attribute.Int("http.status_code", status))
				if status >= http.StatusInternalServerError {
					span.SetStatus(codes.Error, http.StatusText(status))
				}
				span.End()
				if metricsOff {
					return
				}
				inFlight.Add(ctx, -1, metric.WithAttributes(methodAttr))
				duration.Record(ctx, time.Since(began).Seconds(), metric.WithAttributes(methodAttr,
					attribute.String("http.route", route), attribute.String("http.status_class", statusClass(status))))
			}()
			next.ServeHTTP(ww, r.WithContext(ctx))
		})
	}
}

func isStream(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/notifications/stream")
}

func statusClass(status int) string {
	return strconv.Itoa(status/100) + "xx"
}
