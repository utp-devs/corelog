package postgres_test

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
	"github.com/jhonsferg/corelog/internal/platform/eventbus"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/bustest"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/postgres"
)

func TestConformance(t *testing.T) {
	bustest.Run(t, func(t *testing.T) eventbus.Bus {
		bus := postgres.New(testdb.New(t))
		t.Cleanup(func() { _ = bus.Close() })
		return bus
	})
}
