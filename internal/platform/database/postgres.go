package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/jhonsferg/corelog/internal/platform/config"
)

func NewPostgres(cfg config.DatabaseConfig) (*sqlx.DB, error) {
	db, err := sqlx.Connect("pgx", cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("database: connect: %w", err)
	}

	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("database: ping: %w", err)
	}

	return db, nil
}

// Session pool limits. The session handle serves advisory locks and the LISTEN connection only. Every process
// holds one connection per lock in use (the scheduler leader keeps one for its whole term), so the limit covers
// the dispatchers, the leader and the lifecycle jobs of one process. Behind PgBouncer each open connection pins one
// server connection of the session pool, so keep it small.
const (
	sessionMaxOpenConns = 8
	sessionMaxIdleConns = 2
)

// OpenSession returns the handle for work that needs one PostgreSQL session. When the session database is the
// same as the main one it returns main itself, so nothing changes for a single database. Otherwise it opens a
// small separate pool on the session database.
func OpenSession(cfg config.DatabaseConfig, main *sqlx.DB) (*sqlx.DB, error) {
	if !cfg.SplitSession() {
		return main, nil
	}
	session := cfg.Session()
	session.MaxOpenConns = sessionMaxOpenConns
	session.MaxIdleConns = sessionMaxIdleConns
	return NewPostgres(session)
}
