// Package memory implements eventbus.Bus inside one process. It keeps the whole
// stream in memory, so it is meant for tests and single-instance runs. Durable
// positions live in the Bus instance: a subscriber that is closed and subscribed
// again with the same Name resumes where it stopped, but a new Bus starts empty.
//
// Each durable name is served by one worker goroutine that handles messages one
// at a time, in publish order. Queue group members receive a message from the
// worker, chosen by a hash of its Subject, so one subject always goes to the same
// member. Processing is therefore serial per durable name; it is not parallel.
package memory

import (
	"context"
	"errors"
	"hash/fnv"
	"sync"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
)

// errMemberGone reports that a member stopped while a message was being handed to it.
var errMemberGone = errors.New("eventbus: member closed")

// Bus is the in-memory implementation of eventbus.Bus.
type Bus struct {
	mu      sync.Mutex
	closed  bool
	log     []eventbus.Message
	seen    map[string]time.Time
	durable map[string]*durable
	// changed is closed and replaced whenever a message is published or the
	// membership of a durable name changes. Workers wait on it.
	changed chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	now     func() time.Time
}

// durable is the state of one durable name.
type durable struct {
	name    string
	queue   string
	cursor  int // index in the log of the next message to deliver
	members []*member
	// stop cancels the worker. done is closed when the worker returns.
	stop context.CancelFunc
	done chan struct{}
}

type member struct {
	sub     eventbus.Subscription
	opts    eventbus.Options
	handler eventbus.Handler
	work    chan delivery
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	bus     *Bus
	owner   *durable
}

type delivery struct {
	msg   eventbus.Message
	reply chan error
}

// New returns an empty in-memory bus.
func New() *Bus {
	ctx, cancel := context.WithCancel(context.Background())
	return &Bus{
		seen:    make(map[string]time.Time),
		durable: make(map[string]*durable),
		changed: make(chan struct{}),
		ctx:     ctx,
		cancel:  cancel,
		now:     time.Now,
	}
}

// signal wakes every waiting worker. Must be called with mu held.
func (b *Bus) signal() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// Publish appends msg unless its ID was accepted within the dedupe window.
func (b *Bus) Publish(_ context.Context, msg eventbus.Message) error {
	if err := msg.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return eventbus.ErrClosed
	}
	now := b.now()
	for id, at := range b.seen {
		if now.Sub(at) > eventbus.DedupeWindow {
			delete(b.seen, id)
		}
	}
	if _, dup := b.seen[msg.ID]; dup {
		return nil
	}
	b.seen[msg.ID] = now
	b.log = append(b.log, clone(msg))
	b.signal()
	return nil
}

// Subscribe registers a subscriber for the durable name in sub.
func (b *Bus) Subscribe(_ context.Context, sub eventbus.Subscription, handler eventbus.Handler) (eventbus.Subscriber, error) {
	if err := sub.Validate(); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("eventbus: handler is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, eventbus.ErrClosed
	}
	d, ok := b.durable[sub.Name]
	if !ok {
		d = &durable{name: sub.Name, queue: sub.Queue}
		b.durable[sub.Name] = d
	}
	if len(d.members) > 0 && (sub.Queue == "" || sub.Queue != d.queue) {
		return nil, eventbus.ErrNameInUse
	}
	if len(d.members) == 0 {
		d.queue = sub.Queue
	}

	mctx, cancel := context.WithCancel(b.ctx)
	m := &member{
		sub:     sub,
		opts:    sub.Options.WithDefaults(),
		handler: handler,
		work:    make(chan delivery),
		ctx:     mctx,
		cancel:  cancel,
		done:    make(chan struct{}),
		bus:     b,
		owner:   d,
	}
	d.members = append(d.members, m)
	b.wg.Add(1)
	go m.loop()
	if d.stop == nil {
		wctx, wcancel := context.WithCancel(b.ctx)
		done := make(chan struct{})
		d.stop = wcancel
		d.done = done
		b.wg.Add(1)
		go b.runDurable(wctx, d, done)
	}
	b.signal()
	return m, nil
}

// Close stops every worker and member and waits for them to exit. It is idempotent.
func (b *Bus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.mu.Unlock()
	b.cancel()
	b.wg.Wait()
	return nil
}

// Close stops this subscriber. The durable position stays where it is.
func (m *member) Close() error {
	b := m.bus
	b.mu.Lock()
	for i, x := range m.owner.members {
		if x == m {
			m.owner.members = append(m.owner.members[:i], m.owner.members[i+1:]...)
			break
		}
	}
	last := len(m.owner.members) == 0
	b.mu.Unlock()

	m.cancel()
	<-m.done

	if last {
		b.mu.Lock()
		stop, done := m.owner.stop, m.owner.done
		m.owner.stop, m.owner.done = nil, nil
		b.signal()
		b.mu.Unlock()
		if stop != nil {
			stop()
			<-done
		}
	}
	return nil
}

// loop runs handlers for deliveries until the member is cancelled.
func (m *member) loop() {
	defer m.bus.wg.Done()
	defer close(m.done)
	for {
		select {
		case <-m.ctx.Done():
			return
		case d := <-m.work:
			hctx, cancel := context.WithTimeout(m.ctx, m.opts.AckWait)
			err := m.handler(hctx, d.msg)
			cancel()
			d.reply <- err
		}
	}
}

// deliver hands msg to the member and waits for the handler result.
func (m *member) deliver(ctx context.Context, msg eventbus.Message) error {
	reply := make(chan error, 1)
	select {
	case m.work <- delivery{msg: msg, reply: reply}:
	case <-m.done:
		return errMemberGone
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-m.done:
		return errMemberGone
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runDurable delivers the log to the members of one durable name, in order. The
// worker exits when its context is cancelled or when the last member leaves; in
// both cases it clears the durable's worker fields so a later Subscribe starts one.
func (b *Bus) runDurable(ctx context.Context, d *durable, done chan struct{}) {
	defer b.wg.Done()
	defer close(done)
	defer b.release(d, done)
	for {
		b.mu.Lock()
		changed := b.changed
		if d.cursor >= len(b.log) {
			b.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
			continue
		}
		msg := b.log[d.cursor]
		b.mu.Unlock()

		if !b.handleOne(ctx, d, msg) {
			return
		}
		b.mu.Lock()
		d.cursor++
		b.mu.Unlock()
	}
}

// release clears the worker fields of d if they still belong to done.
func (b *Bus) release(d *durable, done chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d.done == done {
		d.stop = nil
		d.done = nil
	}
}

// handleOne delivers msg until it is acknowledged or given up. It returns false
// when the worker must stop without acknowledging msg.
func (b *Bus) handleOne(ctx context.Context, d *durable, msg eventbus.Message) bool {
	attempts := 0
	for {
		m, live := b.pick(d, msg)
		if m == nil {
			// No member wants the message (skip it), or no member is left (stop, keep it pending).
			return live
		}
		err := m.deliver(ctx, msg)
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(err, errMemberGone) {
			continue
		}
		if err == nil {
			return true
		}
		if errors.Is(err, eventbus.ErrPermanent) {
			m.opts.OnDeadLetter(ctx, msg, err)
			return true
		}
		attempts++
		if attempts >= m.opts.MaxDeliver {
			m.opts.OnDeadLetter(ctx, msg, err)
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(m.opts.Backoff(attempts)):
		}
	}
}

// pick chooses the member for msg among those whose filter matches. It returns a
// nil member when no member matches; live reports whether any member is still
// subscribed at all.
func (b *Bus) pick(d *durable, msg eventbus.Message) (m *member, live bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	live = len(d.members) > 0
	var candidates []*member
	for _, x := range d.members {
		if x.sub.Matches(msg) {
			candidates = append(candidates, x)
		}
	}
	if len(candidates) == 0 {
		return nil, live
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(msg.Subject))
	return candidates[int(h.Sum32()%uint32(len(candidates)))], live
}

func clone(msg eventbus.Message) eventbus.Message {
	out := msg
	out.Payload = append([]byte(nil), msg.Payload...)
	if msg.Headers != nil {
		out.Headers = make(map[string]string, len(msg.Headers))
		for k, v := range msg.Headers {
			out.Headers[k] = v
		}
	}
	return out
}
