package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
)

// The leader lock is a session advisory lock. WithLeaderDB routes it to the session handle: the main handle here
// points at a closed port, so the scheduler can only become leader through the other handle.
func TestLeaderLockUsesTheLeaderHandle(t *testing.T) {
	leaderDB := testdb.New(t)
	broken, err := sqlx.Open("pgx", "host=127.0.0.1 port=1 user=u password=p dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broken.Close() }()

	s := NewScheduler(broken, discardLogger()).WithLeaderDB(leaderDB).WithLeaderTiming(20*time.Millisecond, 20*time.Millisecond)
	ctx := context.Background()
	s.Start(ctx)
	defer s.Stop()
	waitFor(t, 10*time.Second, s.IsLeader)
}
