package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/issue/application/usecase"
	"github.com/jhonsferg/corelog/internal/issue/domain"
)

// A transition that changes a custom field records an activity named "custom.cf_<32 hex digits>", 42 characters.
// That name did not fit the original VARCHAR(40) of activities.field_name and every such transition failed.
func TestActivityRecordsCustomFieldTransitionName(t *testing.T) {
	e := newV2Env(t)
	ctx := context.Background()
	issue := e.newIssue(t, "Campo personalizado")

	fieldID := uuid.New()
	name := "custom." + usecase.CustomFieldKey(fieldID)
	if len(name) != 42 {
		t.Fatalf("custom field activity name has %d characters, want 42", len(name))
	}
	oldValue, newValue := "3", "8"
	activity := &domain.Activity{
		IssueID:   issue.ID,
		ActorID:   e.lead,
		Action:    "field_changed",
		FieldName: &name,
		OldValue:  &oldValue,
		NewValue:  &newValue,
		CreatedAt: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC),
	}
	if err := e.collab.SaveActivity(ctx, activity); err != nil {
		t.Fatalf("SaveActivity with custom field name: %v", err)
	}

	var stored string
	if err := e.db.Get(&stored, `SELECT field_name FROM activities WHERE id = $1`, activity.ID); err != nil {
		t.Fatal(err)
	}
	if stored != name {
		t.Fatalf("stored field_name = %q, want %q", stored, name)
	}
}
