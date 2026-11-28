package config

import (
	"fmt"
	"os"
)

// Pooler values for DB_POOLER.
const (
	// PoolerNone connects straight to PostgreSQL (default).
	PoolerNone = "none"
	// PoolerPgBouncer marks the main connection as going through PgBouncer in transaction mode. The session
	// database (DB_SESSION_*) must then point at a PgBouncer database in session mode.
	PoolerPgBouncer = "pgbouncer"
)

// Defaults of the connection pool when DB_POOLER=pgbouncer and DB_MAX_OPEN_CONNS is not set. PgBouncer multiplexes
// the clients, so the application needs fewer connections of its own.
const pgbouncerMaxConns = 10

// Session returns the database used for work that needs one PostgreSQL session (advisory locks and
// LISTEN). Each DB_SESSION_* variable falls back to the matching DB_* value, so without overrides it is the same
// database.
func (d DatabaseConfig) Session() DatabaseConfig {
	s := d
	if d.SessionHost != "" {
		s.Host = d.SessionHost
	}
	if d.SessionPort != "" {
		s.Port = d.SessionPort
	}
	if d.SessionName != "" {
		s.Name = d.SessionName
	}
	return s
}

// SessionDSN is the connection string of the session database. It equals DSN when no DB_SESSION_* variable
// points elsewhere.
func (d DatabaseConfig) SessionDSN() string {
	return d.Session().DSN()
}

// SplitSession reports whether the session database is a different database (or endpoint) than the main one.
func (d DatabaseConfig) SplitSession() bool {
	s := d.Session()
	return s.Host != d.Host || s.Port != d.Port || s.Name != d.Name
}

// validateDatabase checks the pooler settings. Behind PgBouncer the session database must be a separate
// PgBouncer database in session mode: with the transaction pool the advisory locks and LISTEN would land on
// connections that other requests reuse.
func (d DatabaseConfig) validateDatabase() error {
	switch d.Pooler {
	case PoolerNone:
		return nil
	case PoolerPgBouncer:
		if !d.SplitSession() {
			return fmt.Errorf("config: DB_POOLER=pgbouncer needs DB_SESSION_NAME (or DB_SESSION_HOST/DB_SESSION_PORT) " +
				"pointing at the session-mode database of PgBouncer, not the transaction-mode one")
		}
		return nil
	default:
		return fmt.Errorf("config: DB_POOLER must be %q or %q, got %q", PoolerNone, PoolerPgBouncer, d.Pooler)
	}
}

// applyPoolerDefaults lowers the pool sizes behind PgBouncer unless the operator set them explicitly.
func (d *DatabaseConfig) applyPoolerDefaults() {
	if d.Pooler != PoolerPgBouncer {
		return
	}
	if os.Getenv("DB_MAX_OPEN_CONNS") == "" {
		d.MaxOpenConns = pgbouncerMaxConns
	}
	if os.Getenv("DB_MAX_IDLE_CONNS") == "" {
		d.MaxIdleConns = pgbouncerMaxConns
	}
}
