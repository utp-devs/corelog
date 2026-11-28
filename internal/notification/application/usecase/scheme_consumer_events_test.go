package usecase

import (
	"context"
	"testing"

	"github.com/jhonsferg/corelog/internal/notification/domain"
	"github.com/jhonsferg/corelog/internal/platform/events"
)

// TestSchemeConsumerReactsToPublishedWorklogAndCommentNames checks that the consumer subscribes to the event names
// the producers really publish: issue.worklogged for time logs and comment.updated for comment edits.
func TestSchemeConsumerReactsToPublishedWorklogAndCommentNames(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	consumer := NewSchemeConsumer(f.engine)
	all := []domain.Recipient{{Type: domain.RecipientReporter}}
	pid := f.project
	stored := f.schemes.stored[scopeKey(f.org, &pid)]
	for _, event := range []domain.Event{domain.EventWorklogLogged, domain.EventCommentEdited} {
		rule := domain.Rule{Event: event, Channels: []domain.Channel{domain.ChannelInApp}, Recipients: all}
		stored.Scheme.Rules = append([]domain.Rule{rule}, stored.Scheme.Rules...)
	}
	f.schemes.stored[scopeKey(f.org, &pid)] = stored

	actor, project := f.actor, f.project
	issuePayload := map[string]any{"issue_id": f.issue.String()}
	handle := func(id int64, typ string, payload map[string]any) {
		t.Helper()
		if err := consumer.Handle(ctx, events.Event{ID: id, Type: typ, ActorID: &actor, ProjectID: &project, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}

	handle(1, "worklog.logged", issuePayload) // retired name: nobody publishes it
	if n := len(f.notes.items); n != 0 {
		t.Fatalf("retired worklog.logged produced %d notices", n)
	}
	// The worklog service publishes the issue as the aggregate, which the consumer resolves when no issue_id is present.
	issueAgg := f.issue
	if err := consumer.Handle(ctx, events.Event{ID: 2, Type: "issue.worklogged", ActorID: &actor, ProjectID: &project, EntityType: "issue", EntityID: &issueAgg, Payload: map[string]any{"worklog_id": f.issue.String(), "time_spent_seconds": 60}}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.notes.items); n != 1 {
		t.Fatalf("issue.worklogged produced %d notices, want 1", n)
	}
	handle(3, "comment.updated", map[string]any{"comment_id": f.issue.String(), "issue_id": f.issue.String()})
	if n := len(f.notes.items); n != 2 {
		t.Fatalf("comment.updated produced %d notices, want 2", n)
	}
}
