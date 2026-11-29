package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/config"
	"github.com/jhonsferg/corelog/internal/platform/database"
	"github.com/jhonsferg/corelog/internal/platform/httpserver"
	"github.com/jhonsferg/corelog/internal/platform/logger"
	appmw "github.com/jhonsferg/corelog/internal/platform/middleware"
	"github.com/jhonsferg/corelog/internal/platform/telemetry"
	userpostgres "github.com/jhonsferg/corelog/internal/user/adapter/out/postgres"
)

// Main is the entry point shared by the binaries: it reports a fatal startup error and exits non-zero.
func Main(sel Selection) {
	if err := Run(sel); err != nil {
		slog.Error("fatal startup error", "error", err)
		os.Exit(1)
	}
}

// Run starts the process with the selected runtimes and blocks until it receives SIGINT/SIGTERM or the HTTP
// listener fails. Shutdown order: stop accepting requests, cancel the background runtimes, wait for them
// (bounded by the shutdown timeout), close the database last.
func Run(sel Selection) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := requireTwoFactorKey(cfg); err != nil {
		return err
	}
	if err := configureAccessTokens(cfg.Auth); err != nil {
		return err
	}

	log := logger.New(cfg.Server.Env).With("runtimes", strings.Join(sel.Names, ","))

	var db *sqlx.DB
	db, err = database.NewPostgres(cfg.Database)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }() // runs last: every goroutine below has been waited for
	// The session handle serves the advisory locks and LISTEN. Without DB_SESSION_* it is the same handle.
	sessionDB, err := database.OpenSession(cfg.Database, db)
	if err != nil {
		return err
	}
	if sessionDB != db {
		defer func() { _ = sessionDB.Close() }()
	}
	log.Info("connected to database", "driver", "postgresql")

	// Tracing and metrics are off unless TELEMETRY_ENABLED=true. The exporter is flushed before the database closes.
	shutdownTelemetry, err := telemetry.Setup(context.Background(), telemetry.FromConfig(cfg.Telemetry, cfg.Server.Env), log)
	if err != nil {
		return err
	}
	defer func() {
		flushCtx, flush := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
		defer flush()
		if err := shutdownTelemetry(flushCtx); err != nil {
			log.Warn("telemetry shutdown failed", "error", err)
		}
	}()
	if cfg.Telemetry.MetricsOn() {
		if err := telemetry.RegisterDBStats(db); err != nil {
			log.Warn("database pool metrics not registered", "error", err)
		}
	}

	if sel.ServesHTTP() {
		if err := ensureLegalDocuments(context.Background(), db, log); err != nil {
			return err
		}
		// Every authenticated request confirms its session is still active (revocation and deactivated accounts).
		appmw.SetSessionValidator(userpostgres.NewSessionRepository(db).Validate)
	}

	a, err := buildApp(cfg, db, log, sel.ServesHTTP())
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log.Info("starting runtimes")
	waitRuntimes := startRuntimes(ctx, sel.Names, runtimeDeps{cfg: cfg, db: db, sessionDB: sessionDB, log: log, app: a})

	var stopping atomic.Bool
	var srv *http.Server
	var onShutdown func()
	if sel.ServesHTTP() {
		server := httpserver.New(cfg.Server, a.Router)
		srv = server.HTTPServer()
		if a.stream != nil {
			// Open streams never end by themselves: close them on shutdown or Shutdown would wait for them.
			srv.RegisterOnShutdown(a.stream.hub.Close)
		}
	} else {
		srv = newAdminServer(db, &stopping)
		onShutdown = func() { stopping.Store(true) }
	}

	serverErrors := make(chan error, 1)
	go func() {
		log.Info("server listening", "addr", srv.Addr, "env", cfg.Server.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- err
		}
	}()

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(shutdown)

	var runErr error
	select {
	case runErr = <-serverErrors:
	case sig := <-shutdown:
		log.Info("shutdown signal received", "signal", sig.String())
	}

	if onShutdown != nil {
		onShutdown()
	}
	stopCtx, stop := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer stop()
	if err := srv.Shutdown(stopCtx); err != nil && runErr == nil {
		runErr = err
	}
	cancel()
	if !waitWithin(stopCtx, waitRuntimes) {
		log.Warn("background runtimes did not stop within the shutdown timeout")
	}
	if runErr == nil {
		log.Info("stopped gracefully")
	}
	return runErr
}

// waitWithin runs wait and reports whether it returned before ctx ended.
func waitWithin(ctx context.Context, wait func()) bool {
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
