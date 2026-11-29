package jobs

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A job listed in SCHEDULER_DISABLED_JOBS is never registered or executed, while the other jobs keep running.
func TestDisabledJobIsNeverInvoked(t *testing.T) {
	t.Parallel()
	var disabledCalls, enabledCalls atomic.Int32
	s := NewScheduler(nil, discardLogger()).WithDisabledJobs(ParseNames("email-outbox"))
	s.Every("email-outbox", 2*time.Millisecond, func(context.Context) error {
		disabledCalls.Add(1)
		return nil
	})
	s.Every("filter-subscriptions", 2*time.Millisecond, func(context.Context) error {
		enabledCalls.Add(1)
		return nil
	})
	s.Start(context.Background())
	waitFor(t, 5*time.Second, func() bool { return enabledCalls.Load() >= 3 })
	s.Stop()

	if n := disabledCalls.Load(); n != 0 {
		t.Fatalf("disabled job ran %d times", n)
	}
	jobs := s.Jobs()
	if len(jobs) != 1 || jobs[0].Name != "filter-subscriptions" {
		t.Fatalf("registered jobs = %+v, want only filter-subscriptions", jobs)
	}
}

// Names that match no job are accepted without failing: the scheduler only warns about them at start.
func TestUnknownDisabledJobNameIsHarmless(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	s := NewScheduler(nil, discardLogger()).WithDisabledJobs(ParseNames("nope"))
	s.Every("digest", 2*time.Millisecond, func(context.Context) error {
		calls.Add(1)
		return nil
	})
	s.Start(context.Background())
	waitFor(t, 5*time.Second, func() bool { return calls.Load() >= 1 })
	s.Stop()
}
