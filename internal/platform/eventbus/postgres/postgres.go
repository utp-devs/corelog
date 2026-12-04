// Package postgres implements eventbus.Bus on the domain_events outbox table.
//
// Storage mapping: Message.Type is the event type, Message.Subject is stored in
// entity_type, and the rest (ID, headers, content type, occurred time, payload)
// is a JSON envelope in payload. Publish skips a message whose ID was stored
// within the dedupe window.
//
// Consumption follows the dispatcher of the events package. A durable name has a
// cursor row in event_cursors (consumer "eventbus:<name>"). Each poll takes a
// session advisory lock on that name, reads a batch after the cursor, handles it
// in order and advances the cursor after every acknowledged message. Subscribers
// that share a name and a queue group therefore take turns on the same stream,
// and a subscriber without a queue group that is not holding the lock simply
// waits.
//
// Limits:
//   - Attempt counters are kept by the subscriber. After a restart a message that
//     was failing starts again at attempt one.
//   - Rows are ordered by id. Rows committed out of id order by concurrent
//     publishers can be skipped by a cursor, the same limit the dispatcher has.
//   - Publish is not part of the caller's transaction; it uses the bus handle.
//   - The advisory lock needs one PostgreSQL session, so run it on a session-mode
//     connection behind PgBouncer.
//   - A queue-group member waiting for its turn holds a connection for up to one
//     poll interval.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
)

const (
	cursorPrefix = "eventbus:"
	lockTimeout  = 10 * time.Second
	// lockNotAvailable is the SQLSTATE of a lock wait that hit lock_timeout.
	lockNotAvailable = "55P03"
)

// envelope is the JSON stored in domain_events.payload.
type envelope struct {
	MessageID   string            `json:"message_id"`
	Headers     map[string]string `json:"headers,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
	OccurredAt  time.Time         `json:"occurred_at"`
	Body        []byte            `json:"body,omitempty"`
}

// Bus is the PostgreSQL implementation of eventbus.Bus.
type Bus struct {
	db *sqlx.DB
	// dedupe reports the window used by Publish; it is a field so tests can shorten it.
	dedupe time.Duration
	log    *slog.Logger

	mu   sync.Mutex
	subs map[*subscriber]struct{}
	shut bool
}

// New returns a bus that stores messages in db.
func New(db *sqlx.DB) *Bus {
	return &Bus{db: db, dedupe: eventbus.DedupeWindow, log: slog.Default(), subs: make(map[*subscriber]struct{})}
}

const insertSQL = `
INSERT INTO domain_events (type, entity_type, payload, created_at)
SELECT CAST($1 AS TEXT), CAST($2 AS TEXT), CAST($3 AS JSONB), CAST($4 AS TIMESTAMPTZ)
WHERE NOT EXISTS (
    SELECT 1 FROM domain_events
    WHERE type = CAST($1 AS TEXT) AND payload->>'message_id' = CAST($5 AS TEXT) AND created_at > CAST($6 AS TIMESTAMPTZ))`

// Publish stores msg unless its ID was stored within the dedupe window.
func (b *Bus) Publish(ctx context.Context, msg eventbus.Message) error {
	if err := msg.Validate(); err != nil {
		return err
	}
	occurred := msg.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}
	raw, err := json.Marshal(envelope{
		MessageID:   msg.ID,
		Headers:     msg.Headers,
		ContentType: msg.ContentType,
		OccurredAt:  occurred,
		Body:        msg.Payload,
	})
	if err != nil {
		return fmt.Errorf("eventbus: encode message: %w", err)
	}
	now := time.Now().UTC()
	if _, err := b.db.ExecContext(ctx, insertSQL,
		msg.Type, msg.Subject, string(raw), now, msg.ID, now.Add(-b.dedupe)); err != nil {
		return fmt.Errorf("eventbus: publish %s: %w", msg.Type, err)
	}
	return nil
}

// Subscribe starts a poll loop for the durable name in sub.
func (b *Bus) Subscribe(_ context.Context, sub eventbus.Subscription, handler eventbus.Handler) (eventbus.Subscriber, error) {
	if err := sub.Validate(); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("eventbus: handler is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.shut {
		return nil, eventbus.ErrClosed
	}
	s := &subscriber{
		bus:     b,
		sub:     sub,
		opts:    sub.Options.WithDefaults(),
		handler: handler,
		done:    make(chan struct{}),
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	b.subs[s] = struct{}{}
	go s.run()
	return s, nil
}

// Close stops every subscriber. It does not close the database handle, which the caller owns.
func (b *Bus) Close() error {
	b.mu.Lock()
	if b.shut {
		b.mu.Unlock()
		return nil
	}
	b.shut = true
	subs := make([]*subscriber, 0, len(b.subs))
	for s := range b.subs {
		subs = append(subs, s)
	}
	b.mu.Unlock()
	for _, s := range subs {
		_ = s.Close()
	}
	return nil
}

type subscriber struct {
	bus     *Bus
	sub     eventbus.Subscription
	opts    eventbus.Options
	handler eventbus.Handler
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once

	// Retry state, touched only by run.
	retryAt   time.Time
	attemptID int64
	attempts  int
}

// Close stops the poll loop and waits for it to exit.
func (s *subscriber) Close() error {
	s.once.Do(func() {
		s.cancel()
		<-s.done
		s.bus.mu.Lock()
		delete(s.bus.subs, s)
		s.bus.mu.Unlock()
	})
	return nil
}

func (s *subscriber) run() {
	defer close(s.done)
	for {
		if s.ctx.Err() != nil {
			return
		}
		n, err := s.poll()
		if err != nil && s.ctx.Err() == nil {
			s.bus.log.Error("eventbus poll failed", slog.String("subscription", s.sub.Name), slog.String("error", err.Error()))
		}
		// A full batch means a backlog: poll again at once. Otherwise pause, so that
		// other members of a queue group get the lock between polls.
		wait := s.opts.PollInterval
		if err == nil && n == s.opts.BatchSize {
			wait = 0
		}
		if d := time.Until(s.retryAt); d > wait {
			wait = d
		}
		if wait <= 0 {
			continue
		}
		t := time.NewTimer(wait)
		select {
		case <-s.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func lockKey(name string) string { return cursorPrefix + name }

// acquire takes the session lock of the subscription. A member of a queue group that finds it
// held waits for it, up to one poll interval. PostgreSQL queues lock waiters and a waiter makes
// the holder's next try fail, so the members take turns even while a backlog keeps the holder
// polling without pause.
func (s *subscriber) acquire(ctx context.Context, conn *sqlx.Conn) (bool, error) {
	key := lockKey(s.sub.Name)
	var locked bool
	if err := conn.QueryRowContext(ctx,
		`SELECT pg_try_advisory_lock(hashtext($1 || ':' || current_schema()))`, key).Scan(&locked); err != nil {
		return false, fmt.Errorf("try lock: %w", err)
	}
	if locked || s.sub.Queue == "" {
		return locked, nil
	}
	timeout := fmt.Sprintf("%dms", max(s.opts.PollInterval.Milliseconds(), 1))
	if _, err := conn.ExecContext(ctx, `SELECT set_config('lock_timeout', $1, false)`, timeout); err != nil {
		return false, fmt.Errorf("set lock timeout: %w", err)
	}
	_, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtext($1 || ':' || current_schema()))`, key)
	locked = err == nil
	// The connection goes back to the pool, so the session setting must not outlive this wait.
	if _, rerr := conn.ExecContext(context.WithoutCancel(ctx), `RESET lock_timeout`); rerr != nil {
		if locked {
			s.unlock(conn)
		}
		return false, fmt.Errorf("reset lock timeout: %w", rerr)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("wait for lock: %w", err)
	}
	return true, nil
}

// poll handles one batch and returns how many messages were acknowledged.
func (s *subscriber) poll() (int, error) {
	if time.Now().Before(s.retryAt) {
		return 0, nil
	}
	ctx := s.ctx
	conn, err := s.bus.db.Connx(ctx)
	if err != nil {
		return 0, fmt.Errorf("acquire connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	locked, err := s.acquire(ctx, conn)
	if err != nil || !locked {
		return 0, err
	}
	defer s.unlock(conn)

	cursorName := lockKey(s.sub.Name)
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO event_cursors (consumer, last_event_id) VALUES ($1, 0) ON CONFLICT (consumer) DO NOTHING`,
		cursorName); err != nil {
		return 0, fmt.Errorf("ensure cursor: %w", err)
	}
	var cursor int64
	if err := conn.QueryRowContext(ctx,
		`SELECT last_event_id FROM event_cursors WHERE consumer = $1`, cursorName).Scan(&cursor); err != nil {
		return 0, fmt.Errorf("read cursor: %w", err)
	}

	batch, err := s.readBatch(ctx, conn, cursor)
	if err != nil {
		return 0, err
	}
	acked := 0
	for _, row := range batch {
		done, err := s.handle(ctx, row)
		if err != nil {
			return acked, err
		}
		if !done {
			break
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE event_cursors SET last_event_id = $2, updated_at = now() WHERE consumer = $1`,
			cursorName, row.id); err != nil {
			return acked, fmt.Errorf("advance cursor to %d: %w", row.id, err)
		}
		acked++
	}
	return acked, nil
}

// handle runs the handler for one row. done is false when the row must be
// retried later; the cursor then stays before it.
func (s *subscriber) handle(ctx context.Context, row stored) (done bool, err error) {
	if row.id != s.attemptID {
		s.attemptID, s.attempts = row.id, 0
	}
	hctx, cancel := context.WithTimeout(ctx, s.opts.AckWait)
	herr := s.handler(hctx, row.msg)
	cancel()
	if herr == nil {
		s.attempts = 0
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(herr, eventbus.ErrPermanent) {
		s.opts.OnDeadLetter(ctx, row.msg, herr)
		return true, nil
	}
	s.attempts++
	if s.attempts >= s.opts.MaxDeliver {
		s.opts.OnDeadLetter(ctx, row.msg, herr)
		s.attempts = 0
		return true, nil
	}
	s.retryAt = time.Now().Add(s.opts.Backoff(s.attempts))
	return false, nil
}

// stored is one domain_events row decoded as a message.
type stored struct {
	id  int64
	msg eventbus.Message
}

func (s *subscriber) readBatch(ctx context.Context, conn *sqlx.Conn, after int64) ([]stored, error) {
	rows, err := conn.QueryContext(ctx, `
SELECT id, type, entity_type, payload
FROM domain_events
WHERE id > $1 AND ($2 = '' OR type = $2) AND ($3 = '' OR entity_type = $3)
ORDER BY id
LIMIT $4`, after, s.sub.Type, s.sub.Subject, s.opts.BatchSize)
	if err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []stored
	for rows.Next() {
		var (
			id           int64
			typ, subject string
			raw          []byte
		)
		if err := rows.Scan(&id, &typ, &subject, &raw); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		var env envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, fmt.Errorf("decode message %d: %w", id, err)
		}
		out = append(out, stored{id: id, msg: eventbus.Message{
			ID:          env.MessageID,
			Type:        typ,
			Subject:     subject,
			Headers:     env.Headers,
			ContentType: env.ContentType,
			Payload:     env.Body,
			OccurredAt:  env.OccurredAt,
		}})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return out, nil
}

func (s *subscriber) unlock(conn *sqlx.Conn) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), lockTimeout)
	defer cancel()
	if _, err := conn.ExecContext(ctx,
		`SELECT pg_advisory_unlock(hashtext($1 || ':' || current_schema()))`, lockKey(s.sub.Name)); err != nil && s.ctx.Err() == nil {
		// While stopping, a broken connection already released its session lock.
		s.bus.log.Error("release eventbus lock failed", slog.String("subscription", s.sub.Name), slog.String("error", err.Error()))
	}
}
