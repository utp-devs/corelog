package app

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	notificationpostgres "github.com/jhonsferg/corelog/internal/notification/adapter/out/postgres"
	notificationdomain "github.com/jhonsferg/corelog/internal/notification/domain"
	"github.com/jhonsferg/corelog/internal/platform/sse"
)

// TestWorkerNotificationsReachTheHTTPProcessStream proves the split keeps live notifications working: a
// notification saved by the worker (the mention and scheme consumers run there) is announced with NOTIFY on
// the shared channel, and the LISTEN connection of the http process delivers it to its open streams.
func TestWorkerNotificationsReachTheHTTPProcessStream(t *testing.T) {
	dsn := os.Getenv("CORELOG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set CORELOG_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	_, workerApp, deps := newWorkerApp(t)
	db := deps.db

	// The http process: its own hub fed only by its LISTEN connection.
	httpHub := sse.NewHub(sse.Options{MaxPerUser: 5, Buffer: 8})
	httpBus := sse.NewBus(httpHub, nil, dsn, sse.DefaultChannel, discardLog())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); httpBus.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for !httpBus.Listening() {
		if time.Now().After(deadline) {
			t.Fatal("the http process never started listening")
		}
		time.Sleep(20 * time.Millisecond)
	}

	userID := uuid.New()
	if _, err := db.Exec(`INSERT INTO users (id, name, display_name, email, password_hash, role) VALUES ($1, 'w', 'w', $2, 'x', 'user')`,
		userID, "worker-stream-"+userID.String()[:8]+"@example.test"); err != nil {
		t.Fatal(err)
	}
	sub := httpHub.Subscribe(userID, uuid.Nil)
	defer sub.Close()

	// The worker saves the notification through its own repository: only the hook announces it.
	if workerApp.stream == nil {
		t.Fatal("the worker has no stream wiring, so its notifications would never be announced")
	}
	n := &notificationdomain.Notification{UserID: userID, Kind: "mention", Message: "hello", CreatedAt: time.Now().UTC()}
	if err := notificationpostgres.NewNotificationRepository(db).Save(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	select {
	case sig := <-sub.C:
		if sig.Kind != sse.KindNotification || sig.ID != n.ID.String() {
			t.Fatalf("unexpected signal %+v", sig)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the http process did not receive the notification saved by the worker")
	}
}
