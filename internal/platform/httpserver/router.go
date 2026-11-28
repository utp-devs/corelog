package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/jhonsferg/corelog/internal/platform/config"
	appmw "github.com/jhonsferg/corelog/internal/platform/middleware"
)

type RouteRegistrar interface {
	RegisterRoutes(r chi.Router)
}

// RouterOptions carries the hardening settings of the router. The zero value is a safe default.
type RouterOptions struct {
	// HSTS adds Strict-Transport-Security; enable it only behind TLS.
	HSTS bool
	// MaxJSONBodyBytes caps non-multipart request bodies (default 1 MiB).
	MaxJSONBodyBytes int64
	// TrustedProxies decides whose X-Forwarded-For is believed for the client address of events.
	TrustedProxies *appmw.TrustedProxies
	// Logger receives the request log and the recovered panics (default slog.Default()).
	Logger *slog.Logger
	// Ready reports whether the service can take traffic (for example the database answers). When nil, /ready
	// behaves like /health.
	Ready func(ctx context.Context) error
	// ReadyChecks are extra dependency checks run after Ready. Every check must pass for /ready to answer 200; the
	// failing ones are logged (index and error, never in the response). Make each error name its dependency.
	ReadyChecks []func(ctx context.Context) error
	// Telemetry adds the tracing and metrics middleware. Set it from the telemetry switch; when false the router
	// carries no telemetry overhead.
	Telemetry bool
}

// NewRouter builds the router with the default hardening options.
func NewRouter(cfg config.ServerConfig) *chi.Mux { return NewRouterWith(cfg, RouterOptions{}) }

// SafeOrigins removes wildcard and empty entries: the API answers with credentials, so a wildcard origin is never valid.
func SafeOrigins(origins []string) []string {
	out := make([]string, 0, len(origins))
	for _, o := range origins {
		if o = strings.TrimSpace(o); o != "" && !strings.Contains(o, "*") {
			out = append(out, o)
		}
	}
	return out
}

// NewRouterWith builds the router with explicit hardening options.
func NewRouterWith(cfg config.ServerConfig, opts RouterOptions) *chi.Mux {
	if opts.MaxJSONBodyBytes <= 0 {
		opts.MaxJSONBodyBytes = 1 << 20
	}
	readyLog := opts.Logger
	if readyLog == nil {
		readyLog = slog.Default()
	}
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(appmw.EchoRequestID)
	r.Use(appmw.SecurityHeaders(opts.HSTS))
	r.Use(appmw.RequestMeta(opts.TrustedProxies))
	if opts.Telemetry {
		r.Use(appmw.Telemetry(appmw.TelemetryOptions{}))
	}
	r.Use(appmw.RequestLogger(opts.Logger))
	r.Use(appmw.Recoverer(opts.Logger))
	r.Use(timeoutExceptStreams(30 * time.Second))
	r.Use(appmw.BodyLimit(opts.MaxJSONBodyBytes))
	// With no valid origin no CORS headers are sent at all (the library would default to every origin).
	if origins := SafeOrigins(cfg.Origins()); len(origins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   origins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Request-ID"},
			AllowCredentials: true,
			MaxAge:           300,
		}))
	}

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	// Readiness differs from liveness: it fails while a dependency is down so an orchestrator stops routing here.
	r.Get("/ready", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
		defer cancel()
		failed := false
		if opts.Ready != nil {
			if err := opts.Ready(ctx); err != nil {
				readyLog.WarnContext(req.Context(), "readiness check failed", "check", "ready", "error", err.Error())
				failed = true
			}
		}
		for i, check := range opts.ReadyChecks {
			if check == nil {
				continue
			}
			if err := check(ctx); err != nil {
				readyLog.WarnContext(req.Context(), "readiness check failed", "check", i, "error", err.Error())
				failed = true
			}
		}
		if failed {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unavailable"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})

	return r
}

// timeoutExceptStreams applies the request timeout to every route but the live event streams, which stay open
// for hours (each write of a stream carries its own deadline).
func timeoutExceptStreams(d time.Duration) func(http.Handler) http.Handler {
	limited := middleware.Timeout(d)
	return func(next http.Handler) http.Handler {
		withTimeout := limited(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/notifications/stream") {
				next.ServeHTTP(w, r)
				return
			}
			withTimeout.ServeHTTP(w, r)
		})
	}
}

func Mount(r chi.Router, registrars ...RouteRegistrar) {
	for _, reg := range registrars {
		reg.RegisterRoutes(r)
	}
}
