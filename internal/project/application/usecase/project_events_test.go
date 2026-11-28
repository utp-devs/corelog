package usecase

import (
	"testing"

	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/project/application/port"
	"github.com/jhonsferg/corelog/internal/project/domain"
)

// wantEvent checks one recorded event: type, aggregate scope and a payload key.
func wantEvent(t *testing.T, e port.ProjectEvent, typ string, org, project, actor uuid.UUID) {
	t.Helper()
	if e.Type != typ {
		t.Fatalf("type = %q, want %q", e.Type, typ)
	}
	if e.OrganizationID != org || e.ProjectID != project || e.ActorID != actor {
		t.Fatalf("scope = org %s project %s actor %s", e.OrganizationID, e.ProjectID, e.ActorID)
	}
}

func TestCreateProjectPublishesProjectCreated(t *testing.T) {
	f := newFixture(t)
	events, _ := withLifecycle(f)

	p := createFromTemplate(t, f, f.owner, f.orgA, "CRE", domain.TemplateKanban)

	if len(events.events) != 1 {
		t.Fatalf("events = %v", events.types())
	}
	e := events.events[0]
	wantEvent(t, e, EventProjectCreated, f.orgA, p.ID, f.owner)
	if e.Payload["key"] != "CRE" || e.Payload["name"] != p.Name {
		t.Fatalf("payload = %v", e.Payload)
	}
}

func TestUpdateProjectPublishesProjectUpdated(t *testing.T) {
	f := newFixture(t)
	p := createFromTemplate(t, f, f.owner, f.orgA, "UPD", domain.TemplateKanban)
	events, _ := withLifecycle(f)

	_, err := f.svc.Update(f.ctx, f.owner, "requester", p.ID, domain.UpdateInput{
		Name: "Renamed UPD", Type: domain.ProjectTypeKanban, Visibility: domain.VisibilityOpen, LeadID: f.owner,
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(events.events) != 1 {
		t.Fatalf("events = %v", events.types())
	}
	e := events.events[0]
	wantEvent(t, e, EventProjectUpdated, f.orgA, p.ID, f.owner)
	if e.Payload["name"] != "Renamed UPD" {
		t.Fatalf("payload name = %v", e.Payload["name"])
	}
}

func TestAddMemberPublishesMemberAddedWithRole(t *testing.T) {
	f := newFixture(t)
	p := createFromTemplate(t, f, f.owner, f.orgA, "MEM", domain.TemplateKanban)
	events, _ := withLifecycle(f)

	if _, err := f.svc.AddMember(f.ctx, f.owner, "requester", p.ID, f.member, "contributor"); err != nil {
		t.Fatal(err)
	}

	if len(events.events) != 1 {
		t.Fatalf("events = %v", events.types())
	}
	e := events.events[0]
	wantEvent(t, e, EventProjectMemberAdded, f.orgA, p.ID, f.owner)
	if e.Payload["user_id"] != f.member.String() || e.Payload["role"] != "contributor" {
		t.Fatalf("payload = %v", e.Payload)
	}
}

func TestUpdateMemberRolePublishesRoleChanged(t *testing.T) {
	f := newFixture(t)
	p := createFromTemplate(t, f, f.owner, f.orgA, "ROL", domain.TemplateKanban)
	f.addExplicit(t, p.ID, f.member, "viewer")
	events, _ := withLifecycle(f)

	if _, err := f.svc.UpdateMemberRole(f.ctx, f.owner, "requester", p.ID, f.member, "contributor"); err != nil {
		t.Fatal(err)
	}

	if len(events.events) != 1 {
		t.Fatalf("events = %v", events.types())
	}
	e := events.events[0]
	wantEvent(t, e, EventProjectRoleChanged, f.orgA, p.ID, f.owner)
	if e.Payload["user_id"] != f.member.String() || e.Payload["role"] != "contributor" {
		t.Fatalf("payload = %v", e.Payload)
	}
}
