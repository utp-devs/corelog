package app

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/config"
	"github.com/jhonsferg/corelog/internal/platform/events"
)

// runtimeDeps are what the runtimes need. extraConsumers is a test seam: outbox consumers added to the
// webhooks dispatcher.
type runtimeDeps struct {
	cfg *config.Config
	db  *sqlx.DB
	// sessionDB is the handle of the work that needs one PostgreSQL session (locks, dispatcher connections).
	sessionDB      *sqlx.DB
	log            *slog.Logger
	app            *application
	extraConsumers []events.Consumer
}

// runtimeDef describes one named runtime of the registry. Start blocks until ctx is done.
type runtimeDef struct {
	Name string
	// Async runtimes react to events or jobs and never answer business HTTP; they expose only the admin listener.
	Async bool
	// NeedsDB: the runtime reads and writes PostgreSQL (all of them today).
	NeedsDB bool
	// NeedsHub: the runtime creates notifications or feeds the live stream, so the process wires the stream
	// hook (every saved notification is announced with NOTIFY) and, for http, runs the LISTEN feed.
	NeedsHub bool
	Start    func(ctx context.Context, d runtimeDeps)
}

// registry lists every runtime in start order. The http entry is the synchronous one: the process serves the
// router and its Start only runs the LISTEN connection that feeds the open notification streams.
var registry = []runtimeDef{
	{Name: RuntimeNotificationsDispatch, Async: true, NeedsDB: true, NeedsHub: true, Start: func(ctx context.Context, d runtimeDeps) {
		if err := startCommentMentionDispatcher(ctx, d.cfg, d.db, d.sessionDB, d.log); err != nil {
			d.log.Error("notifications dispatcher stopped", "error", err)
		}
	}},
	{Name: RuntimeAudit, Async: true, NeedsDB: true, Start: func(ctx context.Context, d runtimeDeps) {
		if err := startSecurityRuntime(ctx, d.cfg, d.db, d.sessionDB, d.log); err != nil {
			d.log.Error("audit dispatcher stopped", "error", err)
		}
	}},
	{Name: RuntimeWebhooks, Async: true, NeedsDB: true, Start: func(ctx context.Context, d runtimeDeps) {
		if err := runWebhooks(ctx, d.app.integrations, d.sessionDB, d.log, d.extraConsumers); err != nil {
			d.log.Error("webhooks runtime stopped", "error", err)
		}
	}},
	{Name: RuntimeAutomation, Async: true, NeedsDB: true, NeedsHub: true, Start: func(ctx context.Context, d runtimeDeps) {
		if err := runAutomation(ctx, d.app.integrations, d.sessionDB, d.log); err != nil {
			d.log.Error("automation runtime stopped", "error", err)
		}
	}},
	{Name: RuntimeImports, Async: true, NeedsDB: true, Start: func(ctx context.Context, d runtimeDeps) {
		runImports(ctx, d.app.integrations)
	}},
	{Name: RuntimeScheduler, Async: true, NeedsDB: true, NeedsHub: true, Start: func(ctx context.Context, d runtimeDeps) {
		startJobs(ctx, d.cfg, d.db, d.sessionDB, d.log)
	}},
	{Name: RuntimeHTTP, NeedsDB: true, NeedsHub: true, Start: func(ctx context.Context, d runtimeDeps) {
		if d.app != nil && d.app.stream != nil {
			d.app.stream.bus.Run(ctx)
		}
	}},
}

func lookupRuntime(name string) *runtimeDef {
	for i := range registry {
		if registry[i].Name == name {
			return &registry[i]
		}
	}
	return nil
}

func allRuntimeNames() []string {
	names := make([]string, len(registry))
	for i, def := range registry {
		names[i] = def.Name
	}
	return names
}

// startRuntimes launches each named runtime in its own goroutine, in registry order, and returns a function
// that waits for all of them. A name that is not in the registry is ignored (ResolveSelection validates it).
func startRuntimes(ctx context.Context, names []string, d runtimeDeps) (wait func()) {
	if d.sessionDB == nil {
		// Callers that do not split the session database (tests) use the main handle.
		d.sessionDB = d.db
	}
	var wg sync.WaitGroup
	for _, name := range names {
		def := lookupRuntime(name)
		if def == nil {
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); def.Start(ctx, d) }()
	}
	return wg.Wait
}
