package app

import (
	"context"
	"io"
	"log/slog"
	"runtime"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/config"
	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
)

// settledGoroutines waits for the goroutine count to stop changing and returns it.
func settledGoroutines() int {
	last := -1
	for i := 0; i < 40; i++ {
		runtime.GC()
		n := runtime.NumGoroutine()
		if n == last {
			return n
		}
		last = n
		time.Sleep(25 * time.Millisecond)
	}
	return last
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newWorkerApp wires the module graph of the worker role (no router) over a throwaway database.
func newWorkerApp(t *testing.T) (*config.Config, *application, runtimeDeps) {
	t.Helper()
	for _, name := range []string{"IMPORTS_DIR", "ATTACHMENTS_DIR", "AVATARS_DIR", "LOGOS_DIR"} {
		t.Setenv(name, t.TempDir())
	}
	return workerAppOn(t, testdb.New(t))
}

// workerAppOn wires another worker module graph over an existing database (a second worker process).
func workerAppOn(t *testing.T, db *sqlx.DB) (*config.Config, *application, runtimeDeps) {
	t.Helper()
	cfg := &config.Config{Auth: config.AuthConfig{JWTSecret: authzSecret, JWTExpiration: time.Hour}}
	a, err := buildApp(cfg, db, discardLog(), false)
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	return cfg, a, runtimeDeps{cfg: cfg, db: db, log: discardLog(), app: a}
}

// TestBackgroundRuntimesStopWithTheirContext starts every runtime of each role, lets them poll, cancels the
// context and checks that all of them return in time and that no goroutine is left behind.
func TestBackgroundRuntimesStopWithTheirContext(t *testing.T) {
	_, _, deps := newWorkerApp(t)
	// Warm up once so pools and lazily started helpers are part of the baseline.
	warm, stopWarm := context.WithCancel(context.Background())
	waitWarm := startRuntimes(warm, RoleAll.Runtimes(), deps)
	time.Sleep(200 * time.Millisecond)
	stopWarm()
	waitWarm()
	baseline := settledGoroutines()

	for _, role := range []Role{RoleAll, RoleWorker, RoleHTTP} {
		t.Run(string(role), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			wait := startRuntimes(ctx, role.Runtimes(), deps)
			time.Sleep(1500 * time.Millisecond) // long enough for several polls
			cancel()
			if !waitWithin(ctxTimeout(t, 10*time.Second), wait) {
				t.Fatalf("runtimes of role %q did not stop after their context was cancelled", role)
			}
		})
	}
	after := settledGoroutines()
	if after > baseline+2 {
		buf := make([]byte, 1<<16)
		n := runtime.Stack(buf, true)
		t.Fatalf("goroutines after the runtimes stopped: %d, before: %d\n%s", after, baseline, buf[:n])
	}
}

func ctxTimeout(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}
