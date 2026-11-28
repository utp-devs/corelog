package telemetry

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
	"go.opentelemetry.io/otel/metric"
)

// RegisterDBStats reports the connection pool of db as observable gauges (open, in use, idle connections and
// the number of waiters). It is cheap while telemetry is disabled: the callback is never called.
func RegisterDBStats(db *sqlx.DB) error {
	return registerDBStats(Meter(), db.Stats)
}

func registerDBStats(meter metric.Meter, stats func() sql.DBStats) error {
	open, err := meter.Int64ObservableGauge("db.client.connections.open", metric.WithDescription("Open connections of the pool."))
	if err != nil {
		return err
	}
	inUse, err := meter.Int64ObservableGauge("db.client.connections.in_use", metric.WithDescription("Connections in use."))
	if err != nil {
		return err
	}
	idle, err := meter.Int64ObservableGauge("db.client.connections.idle", metric.WithDescription("Idle connections."))
	if err != nil {
		return err
	}
	wait, err := meter.Int64ObservableGauge("db.client.connections.wait_count", metric.WithDescription("Total number of waits for a connection."))
	if err != nil {
		return err
	}
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		s := stats()
		o.ObserveInt64(open, int64(s.OpenConnections))
		o.ObserveInt64(inUse, int64(s.InUse))
		o.ObserveInt64(idle, int64(s.Idle))
		o.ObserveInt64(wait, s.WaitCount)
		return nil
	}, open, inUse, idle, wait)
	return err
}
