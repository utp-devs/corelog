package retention

import (
	"context"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/clock"
	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
)

// The lifecycle lock is a session advisory lock taken on the lock handle. The main handle points at a closed
// port, so the job can only run when the lock goes through the other handle.
func TestLifecycleLockUsesTheLockHandle(t *testing.T) {
	lockDB := testdb.New(t)
	broken, err := sqlx.Open("pgx", "host=127.0.0.1 port=1 user=u password=p dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broken.Close() }()

	l := NewLifecycle(broken, clock.RealClock{}, Options{}).WithLockDB(lockDB)
	ran := false
	rep, err := l.locked(context.Background(), lockSoftDeleted, func(context.Context, *Report) error {
		ran = true
		return nil
	})
	if err != nil {
		t.Fatalf("locked: %v", err)
	}
	if !ran || rep.Skipped {
		t.Fatalf("the job did not run under the lock handle: ran=%v skipped=%v", ran, rep.Skipped)
	}
}
