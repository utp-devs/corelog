// Package bustest is the language-neutral conformance suite for eventbus
// adapters. Run calls a factory that returns a fresh, empty bus for each scenario.
// The factory owns cleanup (register t.Cleanup if the bus needs closing).
//
// Scenarios, in the order Run executes them. Another language can re-implement
// the same list against its own adapter:
//
//  1. PublishThenConsume: three messages published before a durable subscription
//     starts are all delivered, in publish order, with every field intact.
//  2. AckRemovesMessage: an acknowledged message is not delivered again while the
//     subscription keeps running.
//  3. NackRetriesThenSucceeds: a handler that fails twice (retryable error) and
//     then succeeds gets the message three times; the next message follows.
//  4. MaxDeliverThenDeadLetter: with MaxDeliver 3, an always-failing message is
//     attempted exactly 3 times and dead-lettered once. A message failing with
//     ErrPermanent is dead-lettered after one attempt. Delivery continues after both.
//  5. DuplicatePublishDeliveredOnce: publishing the same ID twice delivers one
//     message, and the second Publish returns nil.
//  6. QueueGroupSharesLoad: two subscribers with the same name and queue group get
//     all 60 messages between them, each exactly once, and both receive some.
//  7. DifferentGroupsBothReceive: two durable names each receive all messages.
//  8. OrderingPerSubject: with 3 subjects and interleaved publishes, each subject's
//     messages are handled in publish order, even with a queue group of two.
//  9. SlowConsumerLosesNothing: publishing 20 messages returns while the consumer
//     is still slow, and the consumer then receives all 20 in order.
//  10. CloseIsCleanAndLeaksNothing: subscribers and the bus close without error
//     (a second close too), and the goroutine count returns to its baseline.
//  11. ResumeDurableAfterRestart: after acknowledging 3 of 6 messages, closing the
//     subscriber and subscribing again under the same name delivers messages 4 to 6
//     only.
//
// Adapters that keep durable positions outside the process must also pass
// scenario 11 with a new bus instance; the suite only reuses the same instance.
package bustest

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
)

const waitTimeout = 10 * time.Second

// Run executes every scenario, each against a fresh bus from factory.
func Run(t *testing.T, factory func(t *testing.T) eventbus.Bus) {
	t.Helper()
	scenarios := []struct {
		name string
		fn   func(t *testing.T, bus eventbus.Bus)
	}{
		{"PublishThenConsume", publishThenConsume},
		{"AckRemovesMessage", ackRemovesMessage},
		{"NackRetriesThenSucceeds", nackRetriesThenSucceeds},
		{"MaxDeliverThenDeadLetter", maxDeliverThenDeadLetter},
		{"DuplicatePublishDeliveredOnce", duplicatePublishDeliveredOnce},
		{"QueueGroupSharesLoad", queueGroupSharesLoad},
		{"DifferentGroupsBothReceive", differentGroupsBothReceive},
		{"OrderingPerSubject", orderingPerSubject},
		{"SlowConsumerLosesNothing", slowConsumerLosesNothing},
		{"CloseIsCleanAndLeaksNothing", closeIsCleanAndLeaksNothing},
		{"ResumeDurableAfterRestart", resumeDurableAfterRestart},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			sc.fn(t, factory(t))
		})
	}
}

// collector records handler calls safely.
type collector struct {
	mu    sync.Mutex
	msgs  []eventbus.Message
	calls int
}

func (c *collector) add(msg eventbus.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, msg)
	c.calls++
}

func (c *collector) snapshot() []eventbus.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]eventbus.Message(nil), c.msgs...)
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func mustPublish(t *testing.T, bus eventbus.Bus, msg eventbus.Message) {
	t.Helper()
	if err := bus.Publish(context.Background(), msg); err != nil {
		t.Fatalf("publish %s: %v", msg.ID, err)
	}
}

func mustSubscribe(t *testing.T, bus eventbus.Bus, sub eventbus.Subscription, h eventbus.Handler) eventbus.Subscriber {
	t.Helper()
	s, err := bus.Subscribe(context.Background(), sub, h)
	if err != nil {
		t.Fatalf("subscribe %s: %v", sub.Name, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func fastOptions() eventbus.Options {
	return eventbus.Options{
		Backoff:      func(int) time.Duration { return time.Millisecond },
		PollInterval: 5 * time.Millisecond,
	}
}

func msgOf(id, typ, subject string, payload string) eventbus.Message {
	return eventbus.Message{
		ID:          id,
		Type:        typ,
		Subject:     subject,
		Headers:     map[string]string{"trace": "t-" + id},
		ContentType: "application/json",
		Payload:     []byte(payload),
	}
}

func publishThenConsume(t *testing.T, bus eventbus.Bus) {
	want := []eventbus.Message{
		msgOf("m1", "issue.created", "a", `{"n":1}`),
		msgOf("m2", "issue.created", "b", `{"n":2}`),
		msgOf("m3", "issue.updated", "a", `{"n":3}`),
	}
	for _, m := range want {
		mustPublish(t, bus, m)
	}
	var c collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "consume", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { c.add(msg); return nil })
	waitFor(t, "three messages", func() bool { return c.count() == 3 })
	got := c.snapshot()
	for i, w := range want {
		g := got[i]
		if g.ID != w.ID || g.Type != w.Type || g.Subject != w.Subject || g.ContentType != w.ContentType ||
			string(g.Payload) != string(w.Payload) || g.Headers["trace"] != w.Headers["trace"] {
			t.Fatalf("message %d = %+v, want %+v", i, g, w)
		}
	}
}

func ackRemovesMessage(t *testing.T, bus eventbus.Bus) {
	mustPublish(t, bus, msgOf("a1", "t", "s", "{}"))
	var c collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "ack", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { c.add(msg); return nil })
	waitFor(t, "first delivery", func() bool { return c.count() == 1 })
	mustPublish(t, bus, msgOf("a2", "t", "s", "{}"))
	waitFor(t, "second delivery", func() bool { return c.count() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := c.count(); n != 2 {
		t.Fatalf("acknowledged message redelivered: got %d deliveries, want 2", n)
	}
}

func nackRetriesThenSucceeds(t *testing.T, bus eventbus.Bus) {
	mustPublish(t, bus, msgOf("r1", "t", "s", "{}"))
	mustPublish(t, bus, msgOf("r2", "t", "s", "{}"))
	var c collector
	var mu sync.Mutex
	failures := 2
	mustSubscribe(t, bus, eventbus.Subscription{Name: "retry", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error {
			mu.Lock()
			if msg.ID == "r1" && failures > 0 {
				failures--
				mu.Unlock()
				return fmt.Errorf("transient: %w", eventbus.ErrRetry)
			}
			mu.Unlock()
			c.add(msg)
			return nil
		})
	waitFor(t, "both messages", func() bool { return c.count() == 2 })
	got := c.snapshot()
	if got[0].ID != "r1" || got[1].ID != "r2" {
		t.Fatalf("order after retry = %s, %s; want r1, r2", got[0].ID, got[1].ID)
	}
}

func maxDeliverThenDeadLetter(t *testing.T, bus eventbus.Bus) {
	mustPublish(t, bus, msgOf("d1", "t", "s", "{}"))
	mustPublish(t, bus, msgOf("d2", "t", "s", "{}"))
	mustPublish(t, bus, msgOf("d3", "t", "s", "{}"))
	var mu sync.Mutex
	attempts := map[string]int{}
	var dead []string
	var c collector
	opts := fastOptions()
	opts.MaxDeliver = 3
	opts.OnDeadLetter = func(_ context.Context, msg eventbus.Message, _ error) {
		mu.Lock()
		defer mu.Unlock()
		dead = append(dead, msg.ID)
	}
	mustSubscribe(t, bus, eventbus.Subscription{Name: "dead", Options: opts},
		func(_ context.Context, msg eventbus.Message) error {
			mu.Lock()
			attempts[msg.ID]++
			mu.Unlock()
			switch msg.ID {
			case "d1":
				return errors.New("always failing")
			case "d2":
				return fmt.Errorf("bad input: %w", eventbus.ErrPermanent)
			}
			c.add(msg)
			return nil
		})
	waitFor(t, "d3 delivered", func() bool { return c.count() == 1 })
	mu.Lock()
	defer mu.Unlock()
	if attempts["d1"] != 3 {
		t.Errorf("d1 attempts = %d, want 3", attempts["d1"])
	}
	if attempts["d2"] != 1 {
		t.Errorf("d2 attempts = %d, want 1", attempts["d2"])
	}
	if len(dead) != 2 || dead[0] != "d1" || dead[1] != "d2" {
		t.Errorf("dead letters = %v, want [d1 d2]", dead)
	}
}

func duplicatePublishDeliveredOnce(t *testing.T, bus eventbus.Bus) {
	m := msgOf("dup-1", "t", "s", `{"v":1}`)
	mustPublish(t, bus, m)
	if err := bus.Publish(context.Background(), m); err != nil {
		t.Fatalf("second publish returned %v, want nil", err)
	}
	mustPublish(t, bus, msgOf("dup-2", "t", "s", "{}"))
	var c collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "dedupe", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { c.add(msg); return nil })
	waitFor(t, "two distinct messages", func() bool { return c.count() == 2 })
	time.Sleep(30 * time.Millisecond)
	if n := c.count(); n != 2 {
		t.Fatalf("got %d deliveries, want 2", n)
	}
}

// queueGroupSharesLoad publishes 60 messages over 12 subjects to two members of one queue group.
func queueGroupSharesLoad(t *testing.T, bus eventbus.Bus) {
	const n = 60
	var a, b collector
	slow := func(c *collector) eventbus.Handler {
		return func(_ context.Context, msg eventbus.Message) error {
			time.Sleep(time.Millisecond)
			c.add(msg)
			return nil
		}
	}
	// One message per poll lets the members of the group take turns on the lock.
	opts := fastOptions()
	opts.BatchSize = 1
	mustSubscribe(t, bus, eventbus.Subscription{Name: "shared", Queue: "workers", Options: opts}, slow(&a))
	mustSubscribe(t, bus, eventbus.Subscription{Name: "shared", Queue: "workers", Options: opts}, slow(&b))
	for i := 0; i < n; i++ {
		mustPublish(t, bus, msgOf(fmt.Sprintf("q-%d", i), "t", fmt.Sprintf("k%d", i%12), "{}"))
	}
	waitFor(t, "all messages in the group", func() bool { return a.count()+b.count() == n })
	seen := map[string]int{}
	for _, m := range append(a.snapshot(), b.snapshot()...) {
		seen[m.ID]++
	}
	if len(seen) != n {
		t.Fatalf("distinct messages = %d, want %d", len(seen), n)
	}
	for id, k := range seen {
		if k != 1 {
			t.Fatalf("message %s delivered %d times within the group", id, k)
		}
	}
	if a.count() == 0 || b.count() == 0 {
		t.Fatalf("load not shared: member counts %d and %d", a.count(), b.count())
	}
}

func differentGroupsBothReceive(t *testing.T, bus eventbus.Bus) {
	const n = 10
	var ga, gb collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "group-a", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { ga.add(msg); return nil })
	mustSubscribe(t, bus, eventbus.Subscription{Name: "group-b", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { gb.add(msg); return nil })
	for i := 0; i < n; i++ {
		mustPublish(t, bus, msgOf(fmt.Sprintf("g-%d", i), "t", "s", "{}"))
	}
	waitFor(t, "group a", func() bool { return ga.count() == n })
	waitFor(t, "group b", func() bool { return gb.count() == n })
}

func orderingPerSubject(t *testing.T, bus eventbus.Bus) {
	subjects := []string{"x", "y", "z"}
	const perSubject = 10
	for i := 0; i < perSubject; i++ {
		for _, s := range subjects {
			mustPublish(t, bus, msgOf(fmt.Sprintf("o-%s-%d", s, i), "t", s, fmt.Sprintf("%d", i)))
		}
	}
	// Both members record into one collector, so the snapshot is the handling order.
	var all collector
	handler := func(_ context.Context, msg eventbus.Message) error {
		time.Sleep(time.Millisecond)
		all.add(msg)
		return nil
	}
	mustSubscribe(t, bus, eventbus.Subscription{Name: "ordered", Queue: "g", Options: fastOptions()}, handler)
	mustSubscribe(t, bus, eventbus.Subscription{Name: "ordered", Queue: "g", Options: fastOptions()}, handler)
	total := len(subjects) * perSubject
	waitFor(t, "all ordered messages", func() bool { return all.count() == total })
	next := map[string]int{}
	for _, msg := range all.snapshot() {
		var idx int
		if _, err := fmt.Sscanf(string(msg.Payload), "%d", &idx); err != nil {
			t.Fatalf("bad payload %q", msg.Payload)
		}
		if idx != next[msg.Subject] {
			t.Fatalf("subject %s: got index %d, want %d", msg.Subject, idx, next[msg.Subject])
		}
		next[msg.Subject]++
	}
}

func slowConsumerLosesNothing(t *testing.T, bus eventbus.Bus) {
	const n = 20
	release := make(chan struct{})
	var c collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "slow", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error {
			<-release
			c.add(msg)
			return nil
		})
	start := time.Now()
	for i := 0; i < n; i++ {
		mustPublish(t, bus, msgOf(fmt.Sprintf("s-%02d", i), "t", "s", "{}"))
	}
	if d := time.Since(start); d > waitTimeout/2 {
		t.Fatalf("publishing %d messages took %s while the consumer was slow", n, d)
	}
	close(release)
	waitFor(t, "all slow messages", func() bool { return c.count() == n })
	for i, m := range c.snapshot() {
		if want := fmt.Sprintf("s-%02d", i); m.ID != want {
			t.Fatalf("message %d = %s, want %s", i, m.ID, want)
		}
	}
}

func closeIsCleanAndLeaksNothing(t *testing.T, bus eventbus.Bus) {
	baseline := settledGoroutines()
	mustPublish(t, bus, msgOf("c1", "t", "s", "{}"))
	var c collector
	var subs []eventbus.Subscriber
	for i := 0; i < 2; i++ {
		s, err := bus.Subscribe(context.Background(), eventbus.Subscription{Name: fmt.Sprintf("close-%d", i), Options: fastOptions()},
			func(_ context.Context, msg eventbus.Message) error { c.add(msg); return nil })
		if err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		subs = append(subs, s)
	}
	waitFor(t, "delivery before close", func() bool { return c.count() == 2 })
	for _, s := range subs {
		if err := s.Close(); err != nil {
			t.Fatalf("subscriber close: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("second subscriber close: %v", err)
		}
	}
	if err := bus.Close(); err != nil {
		t.Fatalf("bus close: %v", err)
	}
	if err := bus.Close(); err != nil {
		t.Fatalf("second bus close: %v", err)
	}
	deadline := time.Now().Add(waitTimeout)
	for settledGoroutines() > baseline {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines did not return to baseline %d, now %d", baseline, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// settledGoroutines returns the goroutine count after a short pause, so exiting goroutines are gone.
func settledGoroutines() int {
	time.Sleep(20 * time.Millisecond)
	return runtime.NumGoroutine()
}

func resumeDurableAfterRestart(t *testing.T, bus eventbus.Bus) {
	for i := 1; i <= 6; i++ {
		mustPublish(t, bus, msgOf(fmt.Sprintf("p%d", i), "t", "s", "{}"))
	}
	// The first run acknowledges p1 to p3 and blocks on p4 until it is closed.
	var first collector
	s1, err := bus.Subscribe(context.Background(), eventbus.Subscription{Name: "resume", Options: fastOptions()},
		func(ctx context.Context, msg eventbus.Message) error {
			first.add(msg)
			if msg.ID <= "p3" {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		})
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	waitFor(t, "p4 attempted", func() bool { return first.count() >= 4 })
	if err := s1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	mustPublish(t, bus, msgOf("p7", "t", "s", "{}"))

	// The second run must start at p4, the first unacknowledged message.
	var second collector
	mustSubscribe(t, bus, eventbus.Subscription{Name: "resume", Options: fastOptions()},
		func(_ context.Context, msg eventbus.Message) error { second.add(msg); return nil })
	waitFor(t, "p4 to p7", func() bool { return second.count() == 4 })
	if got := ids(second.snapshot()); fmt.Sprint(got) != "[p4 p5 p6 p7]" {
		t.Fatalf("after resume got %v, want [p4 p5 p6 p7]", got)
	}
}

func ids(msgs []eventbus.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}
