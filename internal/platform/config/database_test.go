package config

import (
	"strings"
	"testing"
	"time"
)

func TestSessionDatabaseDefaultsToTheMainOne(t *testing.T) {
	d := DatabaseConfig{Host: "db", Port: "5432", User: "corelog", Password: "pw", Name: "corelog", SSLMode: "disable"}
	if d.SplitSession() {
		t.Fatal("without DB_SESSION_* the session database must be the main one")
	}
	if d.SessionDSN() != d.DSN() {
		t.Fatalf("session DSN %q differs from main DSN %q", d.SessionDSN(), d.DSN())
	}
}

func TestSessionDatabaseOverrides(t *testing.T) {
	d := DatabaseConfig{Host: "db", Port: "5432", User: "corelog", Password: "pw", Name: "corelog", SSLMode: "disable",
		SessionHost: "pgbouncer", SessionPort: "6432", SessionName: "corelog_session"}
	if !d.SplitSession() {
		t.Fatal("DB_SESSION_* pointing elsewhere must split the session database")
	}
	want := "host=pgbouncer port=6432 user=corelog password=pw dbname=corelog_session sslmode=disable"
	if d.SessionDSN() != want {
		t.Fatalf("session DSN = %q, want %q", d.SessionDSN(), want)
	}
	if d.DSN() == d.SessionDSN() {
		t.Fatal("the main DSN must not change when the session database is overridden")
	}
}

func TestSessionDatabasePartialOverride(t *testing.T) {
	d := DatabaseConfig{Host: "db", Port: "5432", Name: "corelog", SessionName: "corelog_session"}
	s := d.Session()
	if s.Host != "db" || s.Port != "5432" || s.Name != "corelog_session" {
		t.Fatalf("partial override: %+v", s)
	}
}

func TestLoadDatabaseDefaults(t *testing.T) {
	for _, k := range []string{"DB_SESSION_HOST", "DB_SESSION_PORT", "DB_SESSION_NAME", "DB_POOLER", "DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS"} {
		t.Setenv(k, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	db := cfg.Database
	if db.Pooler != PoolerNone || db.SplitSession() || db.MaxOpenConns != 25 || db.MaxIdleConns != 25 {
		t.Fatalf("unexpected defaults: %+v", db)
	}
	if db.ConnMaxLifetime != 5*time.Minute {
		t.Fatalf("conn max lifetime = %v", db.ConnMaxLifetime)
	}
}

func TestLoadPgBouncerPoolDefaultsAndOverrides(t *testing.T) {
	t.Setenv("DB_POOLER", "pgbouncer")
	t.Setenv("DB_SESSION_NAME", "corelog_session")
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.MaxOpenConns != 10 || cfg.Database.MaxIdleConns != 10 {
		t.Fatalf("pgbouncer pool defaults: open=%d idle=%d", cfg.Database.MaxOpenConns, cfg.Database.MaxIdleConns)
	}

	t.Setenv("DB_MAX_OPEN_CONNS", "30")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.MaxOpenConns != 30 || cfg.Database.MaxIdleConns != 10 {
		t.Fatalf("explicit DB_MAX_OPEN_CONNS must win: open=%d idle=%d", cfg.Database.MaxOpenConns, cfg.Database.MaxIdleConns)
	}
}

func TestLoadRejectsInvalidPoolerSettings(t *testing.T) {
	t.Setenv("DB_SESSION_NAME", "")
	t.Setenv("DB_SESSION_HOST", "")
	t.Setenv("DB_SESSION_PORT", "")

	t.Setenv("DB_POOLER", "pgbouncer")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DB_SESSION_NAME") {
		t.Fatalf("pgbouncer without a session database must be rejected, got %v", err)
	}

	t.Setenv("DB_POOLER", "haproxy")
	if _, err := Load(); err == nil {
		t.Fatal("an unknown DB_POOLER must be rejected")
	}
}
