package main

import (
	"log/slog"
	"os"

	"github.com/jhonsferg/corelog/cmd/internal/app"
)

func main() {
	sel, err := app.SelectionFromEnv()
	if err != nil {
		slog.Error("fatal startup error", "error", err)
		os.Exit(1)
	}
	app.Main(sel)
}
