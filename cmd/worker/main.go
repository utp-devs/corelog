// Command worker runs the asynchronous runtimes of CoreLog (event dispatchers, scheduled jobs, webhook
// deliveries, automation and imports) without serving the business API. By default it starts every
// asynchronous runtime; RUNTIMES narrows it to some of them. It exposes only /health and /ready on
// WORKER_HTTP_ADDR (default :8081).
package main

import (
	"log/slog"
	"os"

	"github.com/jhonsferg/corelog/cmd/internal/app"
)

func main() {
	sel, err := app.WorkerSelectionFromEnv()
	if err != nil {
		slog.Error("fatal startup error", "error", err)
		os.Exit(1)
	}
	app.Main(sel)
}
