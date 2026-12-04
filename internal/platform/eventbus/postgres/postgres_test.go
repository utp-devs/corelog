package postgres_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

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

// A backlog keeps the lock holder polling without pause. The other member of the queue group
// must still get turns instead of waiting until the backlog is drained.
func TestQueueGroupTakesTurnsOnBacklog(t *testing.T) {
	bus := postgres.New(testdb.New(t))
	t.Cleanup(func() { _ = bus.Close() })

	const n = 40
	for i := 0; i < n; i++ {
		msg := eventbus.Message{ID: fmt.Sprintf("b-%d", i), Type: "t", Subject: "s", Payload: []byte("{}")}
		if err := bus.Publish(context.Background(), msg); err != nil {
			t.Fatalf("publish %s: %v", msg.ID, err)
		}
	}

	var counts [2]atomic.Int64
	opts := eventbus.Options{BatchSize: 1, PollInterval: 5 * time.Millisecond}
	for i := range counts {
		handler := func(context.Context, eventbus.Message) error {
			time.Sleep(2 * time.Millisecond)
			counts[i].Add(1)
			return nil
		}
		sub, err := bus.Subscribe(context.Background(),
			eventbus.Subscription{Name: "backlog", Queue: "workers", Options: opts}, handler)
		if err != nil {
			t.Fatalf("subscribe member %d: %v", i, err)
		}
		t.Cleanup(func() { _ = sub.Close() })
	}

	deadline := time.Now().Add(10 * time.Second)
	for counts[0].Load()+counts[1].Load() < n {
		if time.Now().After(deadline) {
			t.Fatalf("handled %d of %d messages", counts[0].Load()+counts[1].Load(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if counts[0].Load() == 0 || counts[1].Load() == 0 {
		t.Fatalf("members did not take turns: counts %d and %d", counts[0].Load(), counts[1].Load())
	}
}
