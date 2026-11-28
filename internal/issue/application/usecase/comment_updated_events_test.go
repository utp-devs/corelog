package usecase

import (
	"testing"
)

func TestCommentUpdatePublishesCommentUpdated(t *testing.T) {
	f := newCmtFixture(t)
	created := f.create(f.author, "uno").Comment.Comment
	f.clock.at = f.clock.at.Add(1)

	if _, err := f.svc.UpdateComment(f.ctx, f.actor(f.author), created.ID, "dos"); err != nil {
		t.Fatal(err)
	}

	updates := eventsOfType(f.events.list, EventCommentUpdated)
	if len(updates) != 1 {
		t.Fatalf("comment.updated events = %d, want 1", len(updates))
	}
	e := updates[0]
	if e.EntityType != "comment" || e.EntityID == nil || *e.EntityID != created.ID {
		t.Fatalf("aggregate = %q %v, want comment %s", e.EntityType, e.EntityID, created.ID)
	}
	if e.ActorID == nil || *e.ActorID != f.author {
		t.Fatalf("actor = %v, want author", e.ActorID)
	}
	if e.Payload["comment_id"] != created.ID.String() || e.Payload["issue_id"] != f.issue.ID.String() {
		t.Fatalf("payload = %v", e.Payload)
	}
}
