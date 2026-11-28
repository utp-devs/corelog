package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/events"
	"github.com/jhonsferg/corelog/internal/platform/jobs"
)

// probeConsumer counts how many times each outbox event reaches its handler, across every worker.
type probeConsumer struct {
	mu    *sync.Mutex
	seen  map[int64]int
	local *atomic.Int64
}

func (probeConsumer) Name() string { return "two-worker-probe" }

func (c probeConsumer) Handle(_ context.Context, e events.Event) error {
	if e.Type != "probe.event" {
		return nil
	}
	c.mu.Lock()
	c.seen[e.ID]++
	c.mu.Unlock()
	c.local.Add(1)
	return nil
}

// TestTwoWorkersNeverProcessAnEventOrJobTwice runs two instances of the same runtimes over the same database, as two
// worker containers would, and proves that every outbox event reaches the handler exactly once and that the
// scheduled job runs on one of them only.
func TestTwoWorkersNeverProcessAnEventOrJobTwice(t *testing.T) {
	// Two instances of the same single runtimes (a webhooks service and a scheduler service) and two full workers.
	t.Run("webhooks and scheduler runtimes", func(t *testing.T) { twoInstancesOf(t, []string{RuntimeWebhooks, RuntimeScheduler}) })
	t.Run("full worker", func(t *testing.T) { twoInstancesOf(t, RoleWorker.Runtimes()) })
}

func twoInstancesOf(t *testing.T, runtimes []string) {
	const total = 60
	var (
		mu       sync.Mutex
		seen     = map[int64]int{}
		perEvent [2]atomic.Int64
		perJob   [2]atomic.Int64
		nextJob  atomic.Int32
	)

	// Each worker registers the probe job: the scheduler leader runs it, the follower must not.
	saved := jobRegistrars
	registerJobs(func(s *jobs.Scheduler, _ jobDeps) {
		idx := int(nextJob.Add(1)) - 1
		s.Every("two-worker-probe", 50*time.Millisecond, func(context.Context) error {
			perJob[idx].Add(1)
			return nil
		})
	})
	t.Cleanup(func() { jobRegistrars = saved })

	_, _, depsA := newWorkerApp(t) // the second worker shares the first one's database
	cfg, appB, _ := workerAppOn(t, depsA.db)
	depsB := runtimeDeps{cfg: cfg, db: depsA.db, log: discardLog(), app: appB}
	depsA.extraConsumers = []events.Consumer{probeConsumer{&mu, seen, &perEvent[0]}}
	depsB.extraConsumers = []events.Consumer{probeConsumer{&mu, seen, &perEvent[1]}}

	pub := events.NewPostgresPublisher(func(context.Context) sqlx.ExtContext { return depsA.db })
	for i := 0; i < total; i++ {
		if err := pub.Publish(context.Background(), events.Event{Type: "probe.event", EntityType: "probe", Payload: map[string]any{"seq": i}}); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	waitA := startRuntimes(ctx, runtimes, depsA)
	waitB := startRuntimes(ctx, runtimes, depsB)

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(seen) == total
		mu.Unlock()
		if done && perJob[0].Load()+perJob[1].Load() >= 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Keep both workers running for several more polls: a duplicate would show up now.
	time.Sleep(2500 * time.Millisecond)
	cancel()
	waitA()
	waitB()

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != total {
		t.Fatalf("handled %d distinct events, want %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("event %d reached the handler %d times", id, n)
		}
	}
	if sum := perEvent[0].Load() + perEvent[1].Load(); sum != total {
		t.Errorf("handler invocations = %d (worker A %d, worker B %d), want %d", sum, perEvent[0].Load(), perEvent[1].Load(), total)
	}
	if a, b := perJob[0].Load(), perJob[1].Load(); a == 0 && b == 0 || a > 0 && b > 0 {
		t.Errorf("scheduled job ran on worker A %d times and on worker B %d times: exactly one worker must lead", a, b)
	}
}

func TestAdvisoryLockSkipsWhileAnotherProcessHoldsIt(t *testing.T) {
	_, _, deps := newWorkerApp(t)
	entered, release := make(chan struct{}), make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _ = withAdvisoryLock(context.Background(), deps.db, "test-lock", func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	ran, err := withAdvisoryLock(context.Background(), deps.db, "test-lock", func(context.Context) error {
		t.Error("the second holder ran while the first held the lock")
		return nil
	})
	if err != nil || ran {
		t.Fatalf("second holder: ran=%v err=%v", ran, err)
	}
	close(release)
	<-finished
	ran, err = withAdvisoryLock(context.Background(), deps.db, "test-lock", func(context.Context) error { return nil })
	if err != nil || !ran {
		t.Fatalf("the lock was not released: ran=%v err=%v", ran, err)
	}
}
