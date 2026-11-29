package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
)

func TestParseRole(t *testing.T) {
	cases := map[string]Role{"": RoleAll, " ": RoleAll, "all": RoleAll, "ALL": RoleAll, "http": RoleHTTP, " Worker ": RoleWorker}
	for raw, want := range cases {
		got, err := ParseRole(raw)
		if err != nil || got != want {
			t.Errorf("ParseRole(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"api", "workers", "both", "http,worker"} {
		if _, err := ParseRole(raw); err == nil {
			t.Errorf("ParseRole(%q) accepted an invalid role", raw)
		}
	}
	t.Setenv("ROLE", "nope")
	if _, err := RoleFromEnv(); err == nil {
		t.Error("RoleFromEnv accepted an invalid ROLE")
	}
	t.Setenv("ROLE", "")
	if r, err := RoleFromEnv(); err != nil || r != RoleAll {
		t.Errorf("default role = %q, %v; want all", r, err)
	}
}

var asyncRuntimes = []string{RuntimeNotificationsDispatch, RuntimeAudit, RuntimeWebhooks, RuntimeAutomation, RuntimeImports, RuntimeScheduler}

func TestRuntimesPerRole(t *testing.T) {
	// all is exactly what the single process always started (dispatchers, audit, integrations, jobs and the
	// stream feed of the API), now as named runtimes.
	if got, want := RoleAll.Runtimes(), append(slices.Clone(asyncRuntimes), RuntimeHTTP); !slices.Equal(got, want) {
		t.Errorf("all runtimes = %v, want %v", got, want)
	}
	// http starts no dispatcher, job or integration loop.
	if got := RoleHTTP.Runtimes(); !slices.Equal(got, []string{RuntimeHTTP}) {
		t.Errorf("http runtimes = %v", got)
	}
	if got := RoleWorker.Runtimes(); !slices.Equal(got, asyncRuntimes) {
		t.Errorf("worker runtimes = %v, want %v", got, asyncRuntimes)
	}
	for _, def := range registry {
		if !def.NeedsDB || def.Start == nil || def.Async == (def.Name == RuntimeHTTP) {
			t.Errorf("registry entry %q is inconsistent: %+v", def.Name, def)
		}
	}
}

func TestResolveSelection(t *testing.T) {
	sel, err := ResolveSelection("", "")
	if err != nil || !slices.Equal(sel.Names, RoleAll.Runtimes()) || !sel.ServesHTTP() {
		t.Fatalf("default selection = %v, %v", sel.Names, err)
	}
	// RUNTIMES wins over ROLE and comes back in registry order, without duplicates.
	sel, err = ResolveSelection("http", " Webhooks, audit ,webhooks")
	if err != nil || !slices.Equal(sel.Names, []string{RuntimeAudit, RuntimeWebhooks}) || sel.ServesHTTP() {
		t.Fatalf("custom selection = %v, %v", sel.Names, err)
	}
	for _, bad := range []string{"webhook", "audit,nope", ",", "email"} {
		if _, err := ResolveSelection("", bad); err == nil {
			t.Errorf("RUNTIMES=%q was accepted", bad)
		}
	}
	if _, err := ResolveSelection("nope", ""); err == nil {
		t.Error("an invalid ROLE was accepted")
	}
	t.Setenv("RUNTIMES", "")
	if sel, err := WorkerSelectionFromEnv(); err != nil || !slices.Equal(sel.Names, asyncRuntimes) {
		t.Errorf("worker default = %v, %v", sel.Names, err)
	}
	t.Setenv("RUNTIMES", "http,audit")
	if _, err := WorkerSelectionFromEnv(); err == nil {
		t.Error("the worker binary accepted the http runtime")
	}
	t.Setenv("RUNTIMES", "imports")
	if sel, err := WorkerSelectionFromEnv(); err != nil || !slices.Equal(sel.Names, []string{RuntimeImports}) {
		t.Errorf("worker with one runtime = %v, %v", sel.Names, err)
	}
}

func TestWorkerRoleBuildsNoRouter(t *testing.T) {
	_, a, _ := newWorkerApp(t)
	if a.Router != nil {
		t.Fatal("the worker role built the business router")
	}
	if a.integrations == nil || a.stream == nil {
		t.Fatal("the worker needs the integration services and the notification save hook")
	}
	if !RoleHTTP.ServesHTTP() || !RoleAll.ServesHTTP() || RoleWorker.ServesHTTP() {
		t.Error("ServesHTTP is wrong")
	}
}

func TestAdminHandlerServesOnlyHealthAndReady(t *testing.T) {
	db := testdb.New(t)
	var stopping atomic.Bool
	h := newAdminHandler(db, &stopping)
	do := func(method, path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code
	}
	if c := do(http.MethodGet, "/health"); c != http.StatusOK {
		t.Errorf("/health = %d", c)
	}
	if c := do(http.MethodGet, "/ready"); c != http.StatusOK {
		t.Errorf("/ready = %d", c)
	}
	for _, p := range []string{"/api/v1/projects", "/", "/metrics"} {
		if c := do(http.MethodGet, p); c != http.StatusNotFound {
			t.Errorf("%s = %d, want 404 (no business routes)", p, c)
		}
	}
	stopping.Store(true)
	if c := do(http.MethodGet, "/ready"); c != http.StatusServiceUnavailable {
		t.Errorf("/ready while stopping = %d", c)
	}
	if c := do(http.MethodGet, "/health"); c != http.StatusOK {
		t.Errorf("/health while stopping = %d", c)
	}
}

// Removing the event runtimes from RUNTIMES leaves only the others running in this process. The scheduler
// (background jobs) and http stay, so the jobs that were not handed over keep running here.
func TestRuntimesCanDropEventRuntimes(t *testing.T) {
	sel, err := ResolveSelection("", "http,scheduler")
	if err != nil || !slices.Equal(sel.Names, []string{RuntimeScheduler, RuntimeHTTP}) {
		t.Fatalf("selection without the event runtimes = %v, %v", sel.Names, err)
	}
	for _, name := range []string{RuntimeAudit, RuntimeWebhooks, RuntimeNotificationsDispatch, RuntimeAutomation, RuntimeImports} {
		if sel.Has(name) {
			t.Errorf("runtime %s still selected", name)
		}
	}
	t.Setenv("RUNTIMES", "scheduler")
	if sel, err := WorkerSelectionFromEnv(); err != nil || !slices.Equal(sel.Names, []string{RuntimeScheduler}) {
		t.Errorf("worker with the scheduler only = %v, %v", sel.Names, err)
	}
}
