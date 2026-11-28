// Package selector opens the eventbus adapter named by configuration.
package selector

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/memory"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/postgres"
)

// Driver names accepted by Open.
const (
	DriverMemory   = "memory"
	DriverPostgres = "postgres"
)

// Settings carries the resources adapters may need.
type Settings struct {
	// DB is the database used by the postgres driver.
	DB *sqlx.DB
}

// Open returns the adapter for driver. An empty driver means memory.
func Open(driver string, s Settings) (eventbus.Bus, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", DriverMemory:
		return memory.New(), nil
	case DriverPostgres:
		if s.DB == nil {
			return nil, errors.New("eventbus: the postgres driver needs a database")
		}
		return postgres.New(s.DB), nil
	default:
		return nil, fmt.Errorf("eventbus: unknown driver %q (want memory or postgres)", driver)
	}
}
