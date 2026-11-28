package app

import (
	"context"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
)

// defaultWorkerAddr is the listen address of the worker health listener (WORKER_HTTP_ADDR).
const defaultWorkerAddr = ":8081"

// newAdminHandler serves only liveness and readiness for container healthchecks. /health answers 200 while
// the process runs; /ready also needs the database and a process that is not shutting down.
func newAdminHandler(db *sqlx.DB, stopping *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if stopping.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"stopping"}`))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if db != nil {
			if err := db.PingContext(ctx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"database unavailable"}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})
	return mux
}

// newAdminServer builds the worker health listener on WORKER_HTTP_ADDR (default :8081).
func newAdminServer(db *sqlx.DB, stopping *atomic.Bool) *http.Server {
	addr := os.Getenv("WORKER_HTTP_ADDR")
	if addr == "" {
		addr = defaultWorkerAddr
	}
	return &http.Server{
		Addr:              addr,
		Handler:           newAdminHandler(db, stopping),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
	}
}
