// Package nats is the NATS JetStream adapter of the eventbus port.
//
// Mapping. One stream (Config.Stream, default COREDOMAIN) captures the subjects
// "<SubjectRoot>.>" (default "corelog.events.>"). Publish sends each message to
// "<SubjectRoot>.<type>", where every character outside [A-Za-z0-9_-] of the type
// becomes "_" so the result is a valid NATS subject token. The exact type, the
// ordering key (Message.Subject), the content type, the occurrence time and the
// custom headers travel in headers, so the decoded message is identical to the
// published one. Publish sets Nats-Msg-Id to Message.ID, and the server drops a
// repeated ID inside Config.DuplicateWindow (default 2 minutes, a server rule).
//
// Each durable name is one JetStream pull consumer with explicit acknowledgement.
// Subscriptions with the same Name share that consumer, which is the queue group;
// a different Name is a separate consumer that receives every message. Subscription
// options map to the consumer: AckWait (plus a 5 second grace, so the handler
// timeout fires first), MaxDeliver and the redelivery delay of Options.Backoff.
//
// Delivery guarantees:
//   - At least once. A message is acknowledged only after its handler returns nil.
//   - Handler nil acknowledges; ErrPermanent terminates the message and calls
//     OnDeadLetter; any other error is retried with NakWithDelay(Backoff(attempt)),
//     and the message is terminated and dead-lettered when attempt reaches MaxDeliver.
//   - Each durable consumer keeps at most one message unacknowledged (MaxAckPending
//     is 1). Messages are therefore handled one at a time in stream order, and the
//     members of a queue group never run in parallel. This is what keeps the port's
//     ordering rule, at the cost of throughput: a queue group processes one message
//     per round trip. Subject is not part of the transport subject, so ordering is
//     strict across all subjects of a durable name, which is stronger than per-key
//     ordering. A subscription with a Subject filter still consumes every message and
//     skips (acknowledges) the ones it does not match.
//   - A durable consumer survives restarts: JetStream keeps its position and its
//     delivery counters, so a resumed subscription continues after the last acknowledged message.
//   - Deduplication by Message.ID is limited to the stream's duplicate window
//     (2 minutes by default), not the 24 hours of the port. Publish with an ID
//     older than that window stores a second copy.
//   - A delivery interrupted by Subscriber.Close or Bus.Close is negatively
//     acknowledged at once and redelivered. It still counts as an attempt.
//   - Dead letters are reported through Options.OnDeadLetter only. The
//     terminated message stays in the stream; no separate dead-letter stream exists.
//
// The adapter passes conformance scenarios 1 to 11 of package bustest. Scenario 4
// (MaxDeliver) and scenario 11 (resume) rely on JetStream delivery counters and
// durable positions, which the server persists.
package nats

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
)

// Defaults applied by Config.WithDefaults.
const (
	DefaultStream          = "COREDOMAIN"
	DefaultSubjectRoot     = "corelog.events"
	DefaultURL             = "nats://localhost:4222"
	DefaultDuplicateWindow = 2 * time.Minute
	DefaultConnectTimeout  = 5 * time.Second

	// ackWaitGrace is added to the handler timeout for the server-side AckWait, so
	// that the adapter times out and negatively acknowledges before the server
	// redelivers on its own.
	ackWaitGrace = 5 * time.Second
	// closeTimeout bounds how long Close waits for the connection and consumers to drain.
	closeTimeout = 10 * time.Second
)

// Header names written by Publish. Custom Message.Headers travel as JSON in one header,
// because NATS canonicalizes header keys and would change their case.
const (
	hdrType        = "Corelog-Type"
	hdrSubject     = "Corelog-Subject"
	hdrContentType = "Corelog-Content-Type"
	hdrOccurredAt  = "Corelog-Occurred-At"
	hdrHeaders     = "Corelog-Headers"
)

var (
	streamNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	durableNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	tokenUnsafe        = regexp.MustCompile(`[^A-Za-z0-9_-]`)
)

// Config holds the connection and stream settings of the adapter. The zero value
// is not usable until WithDefaults is applied; New does that itself.
type Config struct {
	// URL is the server address, for example nats://localhost:4222.
	URL string
	// Stream is the JetStream stream name. Default COREDOMAIN.
	Stream string
	// SubjectRoot is the prefix of the captured subjects. Default corelog.events.
	// Tests set a unique root so parallel runs on one server do not overlap.
	SubjectRoot string
	// DuplicateWindow is the server-side deduplication window. Default 2 minutes.
	DuplicateWindow time.Duration
	// User and Password enable user/password authentication. Use either these or Token.
	User     string
	Password string
	// Token enables token authentication.
	Token string
	// ConnectTimeout bounds the initial connection and the stream setup. Default 5 seconds.
	ConnectTimeout time.Duration
}

// WithDefaults returns a copy of c with every zero field replaced by its default.
func (c Config) WithDefaults() Config {
	if c.URL == "" {
		c.URL = DefaultURL
	}
	if c.Stream == "" {
		c.Stream = DefaultStream
	}
	if c.SubjectRoot == "" {
		c.SubjectRoot = DefaultSubjectRoot
	}
	if c.DuplicateWindow == 0 {
		c.DuplicateWindow = DefaultDuplicateWindow
	}
	if c.ConnectTimeout == 0 {
		c.ConnectTimeout = DefaultConnectTimeout
	}
	return c
}

// Validate checks a configuration that already has its defaults applied.
func (c Config) Validate() error {
	if !streamNamePattern.MatchString(c.Stream) {
		return errors.New("nats: stream name may only contain letters, digits, '-' and '_'")
	}
	if c.SubjectRoot == "" || strings.ContainsAny(c.SubjectRoot, " \t\r\n*>") || strings.HasSuffix(c.SubjectRoot, ".") {
		return errors.New("nats: subject root is not a valid NATS subject")
	}
	if c.DuplicateWindow <= 0 {
		return errors.New("nats: duplicate window must be positive")
	}
	if c.ConnectTimeout <= 0 {
		return errors.New("nats: connect timeout must be positive")
	}
	if c.User != "" && c.Token != "" {
		return errors.New("nats: use either user and password or a token, not both")
	}
	if (c.User == "") != (c.Password == "") {
		return errors.New("nats: user and password must be set together")
	}
	return nil
}

// String redacts the credentials, so logging a Config never shows them.
func (c Config) String() string {
	return fmt.Sprintf("nats.Config{URL:%s Stream:%s SubjectRoot:%s DuplicateWindow:%s ConnectTimeout:%s credentials:redacted}",
		c.URL, c.Stream, c.SubjectRoot, c.DuplicateWindow, c.ConnectTimeout)
}

// Bus is the NATS JetStream implementation of eventbus.Bus.
type Bus struct {
	cfg    Config
	nc     *nats.Conn
	js     jetstream.JetStream
	closed chan struct{}

	mu     sync.Mutex
	shut   bool
	names  map[string]*nameUse
	active map[*subscriber]struct{}
}

// nameUse tracks the in-process subscribers of one durable name.
type nameUse struct {
	queued bool
	count  int
}

var _ eventbus.Bus = (*Bus)(nil)

// New connects to the server, creates or updates the stream, and returns the bus.
func New(cfg Config) (*Bus, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	closed := make(chan struct{})
	var once sync.Once
	opts := []nats.Option{
		nats.Name("corelog-eventbus"),
		nats.Timeout(cfg.ConnectTimeout),
		nats.ClosedHandler(func(*nats.Conn) { once.Do(func() { close(closed) }) }),
	}
	opts = append(opts, authOptions(cfg)...)
	nc, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, fmt.Errorf("nats: connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("nats: jetstream: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ConnectTimeout)
	defer cancel()
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       cfg.Stream,
		Subjects:   []string{cfg.SubjectRoot + ".>"},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		Duplicates: cfg.DuplicateWindow,
	}); err != nil {
		nc.Close()
		return nil, fmt.Errorf("nats: stream %s: %w", cfg.Stream, err)
	}
	return &Bus{
		cfg:    cfg,
		nc:     nc,
		js:     js,
		closed: closed,
		names:  map[string]*nameUse{},
		active: map[*subscriber]struct{}{},
	}, nil
}

func authOptions(cfg Config) []nats.Option {
	switch {
	case cfg.Token != "":
		return []nats.Option{nats.Token(cfg.Token)}
	case cfg.User != "":
		return []nats.Option{nats.UserInfo(cfg.User, cfg.Password)}
	default:
		return nil
	}
}

// Publish stores msg in the stream. A repeated ID inside the duplicate window returns nil.
func (b *Bus) Publish(ctx context.Context, msg eventbus.Message) error {
	if err := msg.Validate(); err != nil {
		return err
	}
	if strings.ContainsAny(msg.Type+msg.Subject+msg.ContentType, "\r\n") {
		return errors.New("nats: type, subject and content type must not contain line breaks")
	}
	if b.isClosed() {
		return eventbus.ErrClosed
	}
	hdr := nats.Header{}
	hdr.Set(hdrType, msg.Type)
	hdr.Set(hdrSubject, msg.Subject)
	if msg.ContentType != "" {
		hdr.Set(hdrContentType, msg.ContentType)
	}
	if !msg.OccurredAt.IsZero() {
		hdr.Set(hdrOccurredAt, msg.OccurredAt.UTC().Format(time.RFC3339Nano))
	}
	if len(msg.Headers) > 0 {
		raw, err := json.Marshal(msg.Headers)
		if err != nil {
			return fmt.Errorf("nats: encode headers: %w", err)
		}
		hdr.Set(hdrHeaders, string(raw))
	}
	out := &nats.Msg{Subject: b.subjectFor(msg.Type), Header: hdr, Data: msg.Payload}
	if _, err := b.js.PublishMsg(ctx, out, jetstream.WithMsgID(msg.ID)); err != nil {
		return fmt.Errorf("nats: publish %s: %w", msg.ID, err)
	}
	return nil
}

// Subscribe starts a durable pull consumer named sub.Name and delivers to handler.
// ctx only bounds the setup; the subscription runs until its Close or the bus Close.
func (b *Bus) Subscribe(ctx context.Context, sub eventbus.Subscription, handler eventbus.Handler) (eventbus.Subscriber, error) {
	if err := sub.Validate(); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("nats: handler is required")
	}
	opts := sub.Options.WithDefaults()
	queued := sub.Queue != ""

	b.mu.Lock()
	if b.shut {
		b.mu.Unlock()
		return nil, eventbus.ErrClosed
	}
	use := b.names[sub.Name]
	if use != nil && (!queued || !use.queued) {
		b.mu.Unlock()
		return nil, eventbus.ErrNameInUse
	}
	if use == nil {
		use = &nameUse{queued: queued}
		b.names[sub.Name] = use
	}
	use.count++
	b.mu.Unlock()

	release := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		use.count--
		if use.count == 0 {
			delete(b.names, sub.Name)
		}
	}

	filter := b.filterFor(sub.Type)
	stream, err := b.js.Stream(ctx, b.cfg.Stream)
	if err != nil {
		release()
		return nil, fmt.Errorf("nats: stream %s: %w", b.cfg.Stream, err)
	}
	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       durableName(sub.Name),
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		ReplayPolicy:  jetstream.ReplayInstantPolicy,
		FilterSubject: filter,
		AckWait:       opts.AckWait + ackWaitGrace,
		MaxDeliver:    opts.MaxDeliver,
		MaxAckPending: 1,
	})
	if err != nil {
		release()
		return nil, fmt.Errorf("nats: consumer %s: %w", sub.Name, err)
	}

	s := &subscriber{
		bus:     b,
		release: release,
		name:    sub.Name,
		typ:     sub.Type,
		subj:    sub.Subject,
		opts:    opts,
		handler: handler,
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	cc, err := cons.Consume(s.onMessage, jetstream.PullMaxMessages(1))
	if err != nil {
		s.cancel()
		release()
		return nil, fmt.Errorf("nats: consume %s: %w", sub.Name, err)
	}
	s.cc = cc

	b.mu.Lock()
	if b.shut {
		b.mu.Unlock()
		s.stop()
		release()
		return nil, eventbus.ErrClosed
	}
	b.active[s] = struct{}{}
	b.mu.Unlock()
	return s, nil
}

// Close stops every subscription, drains the connection and waits for it to close.
// A second call returns nil.
func (b *Bus) Close() error {
	b.mu.Lock()
	if b.shut {
		b.mu.Unlock()
		return nil
	}
	b.shut = true
	subs := make([]*subscriber, 0, len(b.active))
	for s := range b.active {
		subs = append(subs, s)
	}
	b.mu.Unlock()

	for _, s := range subs {
		_ = s.Close()
	}
	if err := b.nc.Drain(); err != nil && !errors.Is(err, nats.ErrConnectionClosed) {
		return fmt.Errorf("nats: drain: %w", err)
	}
	select {
	case <-b.closed:
		return nil
	case <-time.After(closeTimeout):
		return errors.New("nats: connection did not close in time")
	}
}

func (b *Bus) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.shut
}

func (b *Bus) subjectFor(typ string) string {
	return b.cfg.SubjectRoot + "." + subjectToken(typ)
}

func (b *Bus) filterFor(typ string) string {
	if typ == "" {
		return b.cfg.SubjectRoot + ".>"
	}
	return b.subjectFor(typ)
}

// subjectToken maps any text to one NATS subject token.
func subjectToken(s string) string {
	return tokenUnsafe.ReplaceAllString(s, "_")
}

// durableName returns the consumer name for a subscription name. Names that are
// not plain tokens are hashed, so distinct names stay distinct.
func durableName(name string) string {
	if durableNamePattern.MatchString(name) {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return "x-" + hex.EncodeToString(sum[:8])
}

// subscriber is one running consumer.
type subscriber struct {
	bus     *Bus
	release func()
	name    string
	typ     string
	subj    string
	opts    eventbus.Options
	handler eventbus.Handler

	ctx    context.Context
	cancel context.CancelFunc
	cc     jetstream.ConsumeContext

	// inflight is held for read while a message is handled, and taken for write by
	// Close, so Close returns only after the current handler has returned.
	inflight sync.RWMutex

	once     sync.Once
	closeErr error
}

// Close stops the subscription. Unacknowledged messages stay pending for the durable
// name. A second call returns nil.
func (s *subscriber) Close() error {
	s.once.Do(func() {
		s.stop()
		s.bus.mu.Lock()
		delete(s.bus.active, s)
		s.bus.mu.Unlock()
		s.release()
	})
	return s.closeErr
}

// stop cancels the subscription and waits for the current handler to return.
func (s *subscriber) stop() {
	s.cancel()
	if s.cc != nil {
		s.cc.Stop()
		select {
		case <-s.cc.Closed():
		case <-time.After(closeTimeout):
			slog.Warn("eventbus nats consumer did not stop in time", slog.String("name", s.name))
		}
	}
	s.inflight.Lock()
	s.inflight.Unlock() //nolint:staticcheck // the lock is a barrier, not a critical section
}

// onMessage runs on the consumer goroutine, one message at a time.
func (s *subscriber) onMessage(m jetstream.Msg) {
	s.inflight.RLock()
	defer s.inflight.RUnlock()
	if s.ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	attempt := 1
	if meta, err := m.Metadata(); err == nil && meta != nil {
		attempt = int(meta.NumDelivered)
	}
	msg := decode(m)
	if msg.ID == "" || msg.Type == "" {
		s.deadLetter(m, msg, errors.New("nats: message without id or type headers"))
		return
	}
	if (s.typ != "" && msg.Type != s.typ) || (s.subj != "" && msg.Subject != s.subj) {
		_ = m.Ack()
		return
	}

	hctx, cancel := context.WithTimeout(s.ctx, s.opts.AckWait)
	err := s.handler(hctx, msg)
	cancel()

	switch {
	case err == nil:
		if ackErr := m.Ack(); ackErr != nil {
			slog.Warn("eventbus nats ack failed", slog.String("id", msg.ID), slog.String("error", ackErr.Error()))
		}
	case errors.Is(err, eventbus.ErrPermanent):
		s.deadLetter(m, msg, err)
	case s.ctx.Err() != nil:
		_ = m.Nak()
	case attempt >= s.opts.MaxDeliver:
		s.deadLetter(m, msg, err)
	default:
		if nakErr := m.NakWithDelay(s.opts.Backoff(attempt)); nakErr != nil {
			slog.Warn("eventbus nats nak failed", slog.String("id", msg.ID), slog.String("error", nakErr.Error()))
		}
	}
}

func (s *subscriber) deadLetter(m jetstream.Msg, msg eventbus.Message, cause error) {
	if err := m.Term(); err != nil {
		slog.Warn("eventbus nats term failed", slog.String("id", msg.ID), slog.String("error", err.Error()))
	}
	s.opts.OnDeadLetter(s.ctx, msg, cause)
}

// decode rebuilds the published message from the NATS message.
func decode(m jetstream.Msg) eventbus.Message {
	h := m.Headers()
	msg := eventbus.Message{
		ID:          h.Get(nats.MsgIdHdr),
		Type:        h.Get(hdrType),
		Subject:     h.Get(hdrSubject),
		ContentType: h.Get(hdrContentType),
		Payload:     append([]byte(nil), m.Data()...),
	}
	if raw := h.Get(hdrHeaders); raw != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(raw), &headers); err == nil {
			msg.Headers = headers
		}
	}
	if raw := h.Get(hdrOccurredAt); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			msg.OccurredAt = t
		}
	}
	return msg
}
