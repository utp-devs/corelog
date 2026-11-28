package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func spanCtx() (context.Context, trace.SpanContext) {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(context.Background(), sc), sc
}

func decode(t *testing.T, b *bytes.Buffer) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(b.Bytes(), &m); err != nil {
		t.Fatalf("bad log line %q: %v", b.String(), err)
	}
	return m
}

func TestTraceHandlerAddsIDs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewTraceHandler(slog.NewJSONHandler(&buf, nil))).With("k", "v").WithGroup("g")
	ctx, sc := spanCtx()
	log.InfoContext(ctx, "hello")
	m := decode(t, &buf)
	g, _ := m["g"].(map[string]any)
	if g["trace_id"] != sc.TraceID().String() || g["span_id"] != sc.SpanID().String() {
		t.Fatalf("missing trace ids: %v", m)
	}
}

func TestTraceHandlerNoSpan(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewTraceHandler(slog.NewJSONHandler(&buf, nil)))
	log.Info("hello")
	if m := decode(t, &buf); m["trace_id"] != nil || m["span_id"] != nil {
		t.Fatalf("unexpected trace ids: %v", m)
	}
}

func TestNewTraceHandlerIdempotent(t *testing.T) {
	h := NewTraceHandler(slog.NewJSONHandler(&bytes.Buffer{}, nil))
	if NewTraceHandler(h) != h {
		t.Fatal("double wrapping must return the same handler")
	}
}

func TestWithTrace(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buf, nil))
	WithTrace(context.Background(), base).Info("a")
	if m := decode(t, &buf); m["trace_id"] != nil {
		t.Fatalf("unexpected ids: %v", m)
	}
	buf.Reset()
	ctx, sc := spanCtx()
	WithTrace(ctx, base).Info("b")
	if m := decode(t, &buf); m["trace_id"] != sc.TraceID().String() {
		t.Fatalf("missing ids: %v", m)
	}
}
