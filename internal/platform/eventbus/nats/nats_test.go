package nats_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/bustest"
	natsbus "github.com/jhonsferg/corelog/internal/platform/eventbus/nats"
)

// TestConformance runs the shared suite against a JetStream server named by
// CORELOG_TEST_NATS_URL. Every scenario gets its own stream and subject root, so
// runs against one server do not collide, and the stream is deleted afterwards.
func TestConformance(t *testing.T) {
	url := os.Getenv("CORELOG_TEST_NATS_URL")
	if url == "" {
		t.Skip("CORELOG_TEST_NATS_URL is not set: start a JetStream server (nats:2.15.3-alpine -js) and set it to run the NATS conformance suite")
	}
	bustest.Run(t, func(t *testing.T) eventbus.Bus {
		suffix := randomSuffix(t)
		cfg := natsbus.Config{
			URL:         url,
			Stream:      "CLTEST_" + suffix,
			SubjectRoot: "corelog.test." + suffix,
		}
		bus, err := natsbus.New(cfg)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		t.Cleanup(func() {
			_ = bus.Close()
			deleteStream(t, url, cfg.Stream)
		})
		return bus
	})
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func deleteStream(t *testing.T, url, stream string) {
	t.Helper()
	nc, err := nats.Connect(url, nats.Timeout(5*time.Second))
	if err != nil {
		t.Logf("cleanup connect: %v", err)
		return
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Logf("cleanup jetstream: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := js.DeleteStream(ctx, stream); err != nil && err != jetstream.ErrStreamNotFound {
		t.Logf("cleanup delete stream %s: %v", stream, err)
	}
}
