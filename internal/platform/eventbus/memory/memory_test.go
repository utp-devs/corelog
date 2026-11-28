package memory_test

import (
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/eventbus"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/bustest"
	"github.com/jhonsferg/corelog/internal/platform/eventbus/memory"
)

func TestConformance(t *testing.T) {
	bustest.Run(t, func(t *testing.T) eventbus.Bus {
		bus := memory.New()
		t.Cleanup(func() { _ = bus.Close() })
		return bus
	})
}
