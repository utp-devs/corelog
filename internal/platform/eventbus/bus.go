// Package eventbus is the messaging port of CoreLog. Domain code publishes and
// consumes messages through Bus only. Adapters implement it and are chosen by
// configuration (EVENTBUS_DRIVER): memory for tests and single-instance use,
// postgres on the existing outbox table, and later other brokers.
//
// Delivery semantics. Every adapter must follow these rules:
//
//  1. At-least-once. A message stays pending for a durable subscription until
//     its handler acknowledges it (returns nil), or it is dead-lettered after
//     MaxDeliver failed attempts or on ErrPermanent.
//  2. Handlers must be idempotent. After a crash or a retry the same message can
//     reach a handler again.
//  3. Publish deduplicates by Message.ID within DedupeWindow. A publish with an
//     ID that was already accepted inside the window is a no-op and returns nil.
//  4. Ordering. A durable subscription receives messages in publish order. Queue
//     group members may run concurrently only if the adapter keeps messages with
//     the same Subject in order.
//  5. A durable subscription (Subscription.Name) starts at the beginning of the
//     stream and then continues from its stored position after it is resumed.
//  6. Handler results: nil acknowledges; ErrPermanent (wrapped or not) dead-letters
//     at once; any other error, including one wrapping ErrRetry, is negatively
//     acknowledged and redelivered after Options.Backoff. A handler that runs
//     longer than Options.AckWait is cancelled through its context and counts as
//     a failed attempt.
//
// The conformance scenarios that check these rules are listed in the package
// bustest documentation.
package eventbus

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// DedupeWindow is how long a published message ID is remembered.
const DedupeWindow = 24 * time.Hour

var (
	// ErrRetry marks a handler failure that should be retried. Any non-permanent
	// handler error is retried, so wrapping ErrRetry is optional but explicit.
	ErrRetry = errors.New("eventbus: retry")
	// ErrPermanent marks a handler failure that must not be retried. The message is
	// dead-lettered at once.
	ErrPermanent = errors.New("eventbus: permanent failure")
	// ErrClosed is returned by operations on a closed bus.
	ErrClosed = errors.New("eventbus: bus is closed")
	// ErrNameInUse is returned when a durable name without a queue group already
	// has an active subscriber.
	ErrNameInUse = errors.New("eventbus: durable name already has a subscriber")
)

// Message is one event on the bus.
type Message struct {
	// ID is the idempotency key. It is required and must be unique per message.
	ID string
	// Type names the event, for example "issue.created".
	Type string
	// Subject is the ordering key, usually the id of the entity concerned.
	Subject string
	// Headers carries small metadata. Keys are case-sensitive.
	Headers map[string]string
	// ContentType describes Payload, for example "application/json".
	ContentType string
	// Payload is the opaque body.
	Payload []byte
	// OccurredAt is when the change happened. Zero means the publish time.
	OccurredAt time.Time
}

// Validate checks the fields every adapter requires.
func (m Message) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("eventbus: message id is required")
	}
	if strings.TrimSpace(m.Type) == "" {
		return errors.New("eventbus: message type is required")
	}
	return nil
}

// Handler processes one message. See the delivery rules in the package doc.
type Handler func(ctx context.Context, msg Message) error

// Options tunes one subscription. Zero values select the defaults.
type Options struct {
	// MaxDeliver is the number of failed attempts before dead-lettering. Default 5.
	MaxDeliver int
	// AckWait bounds one handler call. Default 30s.
	AckWait time.Duration
	// Backoff returns the delay before attempt n+1, given n failed attempts. Default DefaultBackoff.
	Backoff func(attempt int) time.Duration
	// OnDeadLetter receives messages that were given up. Default logs a warning.
	OnDeadLetter func(ctx context.Context, msg Message, cause error)
	// BatchSize is how many messages a poll reads (polling adapters). Default 50.
	BatchSize int
	// PollInterval is the delay between polls when idle (polling adapters). Default 200ms.
	PollInterval time.Duration
}

// WithDefaults returns a copy of o with every zero field replaced by its default.
func (o Options) WithDefaults() Options {
	if o.MaxDeliver <= 0 {
		o.MaxDeliver = 5
	}
	if o.AckWait <= 0 {
		o.AckWait = 30 * time.Second
	}
	if o.Backoff == nil {
		o.Backoff = DefaultBackoff
	}
	if o.OnDeadLetter == nil {
		o.OnDeadLetter = func(_ context.Context, msg Message, cause error) {
			slog.Warn("eventbus message dead-lettered",
				slog.String("id", msg.ID), slog.String("type", msg.Type), slog.String("error", cause.Error()))
		}
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 50
	}
	if o.PollInterval <= 0 {
		o.PollInterval = 200 * time.Millisecond
	}
	return o
}

// DefaultBackoff returns 100ms doubled for each attempt, capped at 30s.
func DefaultBackoff(attempt int) time.Duration {
	d := 100 * time.Millisecond
	for i := 1; i < attempt && d < 30*time.Second; i++ {
		d *= 2
	}
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// Subscription describes a durable consumer.
type Subscription struct {
	// Name identifies the durable position. It is required.
	Name string
	// Queue, when set, lets several subscribers with the same Name share the
	// messages: each message goes to one of them. Without Queue a Name has one
	// active subscriber.
	Queue string
	// Type, when set, delivers only messages of that type.
	Type string
	// Subject, when set, delivers only messages with that subject.
	Subject string
	// Options tunes retries and timeouts.
	Options Options
}

// Validate checks the required fields.
func (s Subscription) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("eventbus: subscription name is required")
	}
	return nil
}

// Matches reports whether msg passes the Type and Subject filters.
func (s Subscription) Matches(msg Message) bool {
	return (s.Type == "" || s.Type == msg.Type) && (s.Subject == "" || s.Subject == msg.Subject)
}

// Subscriber is an active subscription.
type Subscriber interface {
	// Close stops the subscription. Messages not acknowledged stay pending for the
	// durable name. Close is idempotent.
	Close() error
}

// Bus publishes messages and runs durable subscriptions.
type Bus interface {
	// Publish stores msg. It returns after the message is accepted, not after it
	// is delivered.
	Publish(ctx context.Context, msg Message) error
	// Subscribe starts delivering to handler. ctx only bounds the call itself; the
	// subscription runs until Subscriber.Close or Bus.Close.
	Subscribe(ctx context.Context, sub Subscription, handler Handler) (Subscriber, error)
	// Close stops every subscription. Publish and Subscribe fail with ErrClosed afterwards.
	Close() error
}
