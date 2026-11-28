package usecase_test

import (
	"context"
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/events"
	"github.com/jhonsferg/corelog/internal/sprint/application/port"
)

// sprintEventRecorder keeps every event published by the sprint service.
type sprintEventRecorder struct {
	list []events.Event
}

func (r *sprintEventRecorder) Publish(_ context.Context, e events.Event) error {
	r.list = append(r.list, e)
	return nil
}

func TestSprintStartAndCompletePublishEvents(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	rec := &sprintEventRecorder{}
	e.svc.WithEvents(rec)

	sp := e.newSprint("Evt 1")
	issue := e.issue(e.project, "work", "task", e.pts(2))
	e.assign(sp.ID, issue)
	e.start(sp.ID)
	if _, err := e.svc.Complete(ctx, e.lead, "user", e.project, sp.ID, port.CompleteInput{Destination: "backlog"}); err != nil {
		t.Fatal(err)
	}

	want := []string{"sprint.started", "sprint.completed"}
	if len(rec.list) != len(want) {
		t.Fatalf("published %d events, want %d", len(rec.list), len(want))
	}
	for i, got := range rec.list {
		if got.Type != want[i] {
			t.Fatalf("event %d type = %q, want %q", i, got.Type, want[i])
		}
		if got.EntityType != "sprint" || got.EntityID == nil || *got.EntityID != sp.ID {
			t.Fatalf("event %d aggregate = %q %v, want sprint %s", i, got.EntityType, got.EntityID, sp.ID)
		}
		if got.ProjectID == nil || *got.ProjectID != e.project {
			t.Fatalf("event %d project = %v", i, got.ProjectID)
		}
		if got.ActorID == nil || *got.ActorID != e.lead {
			t.Fatalf("event %d actor = %v", i, got.ActorID)
		}
		if got.Payload["name"] != "Evt 1" || got.Payload["sprint_id"] != sp.ID.String() {
			t.Fatalf("event %d payload = %v", i, got.Payload)
		}
	}
}
