package database

import (
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/config"
)

func TestOpenSessionReusesTheMainHandleWithoutSplit(t *testing.T) {
	cfg := config.DatabaseConfig{Host: "localhost", Port: "5432", User: "u", Password: "p", Name: "corelog", SSLMode: "disable"}
	main, err := sqlx.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = main.Close() }()

	session, err := OpenSession(cfg, main)
	if err != nil {
		t.Fatal(err)
	}
	if session != main {
		t.Fatal("without DB_SESSION_* the session handle must be the main handle")
	}
}

func TestOpenSessionOpensASeparatePoolWhenSplit(t *testing.T) {
	cfg := config.DatabaseConfig{Host: "127.0.0.1", Port: "1", User: "u", Password: "p", Name: "corelog", SSLMode: "disable",
		SessionPort: "2", SessionName: "corelog_session"}
	main, err := sqlx.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = main.Close() }()

	// Nothing listens on these ports: the split path tries to connect to the session database and fails there,
	// which shows it does not reuse the main handle.
	session, err := OpenSession(cfg, main)
	if err == nil {
		_ = session.Close()
		t.Fatal("expected the separate session pool to fail against an unreachable database")
	}
}
