package app

import (
	"net/http"
	"testing"
)

// outboxSprintEvent is one row of the domain_events outbox for a sprint lifecycle event.
type outboxSprintEvent struct {
	ProjectID string `db:"project_id"`
	SprintID  string `db:"sprint_id"`
	Name      string `db:"name"`
}

// sprintOutboxRows reads the outbox rows of the given type whose aggregate is the sprint.
func sprintOutboxRows(t *testing.T, env *transitionEnv, eventType, sprintID string) []outboxSprintEvent {
	t.Helper()
	var rows []outboxSprintEvent
	err := env.db.Select(&rows, `SELECT COALESCE(project_id::text, '') AS project_id,
			COALESCE(payload->>'sprint_id', '') AS sprint_id,
			COALESCE(payload->>'name', '') AS name
		FROM domain_events
		WHERE type = $1 AND entity_type = 'sprint' AND entity_id = $2::uuid`, eventType, sprintID)
	if err != nil {
		t.Fatalf("query %s events: %v", eventType, err)
	}
	return rows
}

// assertSprintOutboxEvent checks that exactly one event of the type exists for the sprint and
// that its project scope and payload describe that sprint.
func assertSprintOutboxEvent(t *testing.T, env *transitionEnv, eventType, sprintID, projectID, sprintName string) {
	t.Helper()
	rows := sprintOutboxRows(t, env, eventType, sprintID)
	if len(rows) != 1 {
		t.Fatalf("%s events for sprint %s: want 1, got %d", eventType, sprintID, len(rows))
	}
	row := rows[0]
	if row.ProjectID != projectID {
		t.Fatalf("%s project_id: want %s, got %q", eventType, projectID, row.ProjectID)
	}
	if row.SprintID != sprintID || row.Name != sprintName {
		t.Fatalf("%s payload: want sprint_id %s and name %q, got sprint_id %q and name %q",
			eventType, sprintID, sprintName, row.SprintID, row.Name)
	}
}

// TestSprintStartAndCompleteWriteOutboxEvents proves that the real router wires the sprint
// events publisher: starting and completing a sprint each write one outbox row.
func TestSprintStartAndCompleteWriteOutboxEvents(t *testing.T) {
	env := newTransitionEnv(t, "scrum")
	project := env.project.String()
	const sprintName = "Outbox Sprint"

	status, body := env.client.do(http.MethodPost, "/sprints?project_id="+project, env.lead, map[string]any{"name": sprintName})
	if status != http.StatusCreated {
		t.Fatalf("create sprint: %d %v", status, body)
	}
	sprint := tfData(t, body)["id"].(string)

	// A started sprint needs committed work: rank one issue into it.
	issue := env.createIssue(env.contrib)
	rank := map[string]any{"issue_ids": []string{issue}, "target": map[string]any{"sprint_id": sprint}}
	if status, body = env.client.do(http.MethodPut, "/backlog/rank", env.lead, rank); status != http.StatusOK {
		t.Fatalf("rank issue into sprint: %d %v", status, body)
	}

	if rows := sprintOutboxRows(t, env, "sprint.started", sprint); len(rows) != 0 {
		t.Fatalf("sprint.started before start: want 0, got %d", len(rows))
	}
	status, body = env.client.do(http.MethodPost, "/sprints/"+sprint+"/start", env.lead,
		map[string]any{"start_date": "2026-11-02", "end_date": "2026-11-13"})
	if status != http.StatusOK {
		t.Fatalf("start sprint: %d %v", status, body)
	}
	assertSprintOutboxEvent(t, env, "sprint.started", sprint, project, sprintName)
	if rows := sprintOutboxRows(t, env, "sprint.completed", sprint); len(rows) != 0 {
		t.Fatalf("sprint.completed before complete: want 0, got %d", len(rows))
	}

	status, body = env.client.do(http.MethodPost, "/sprints/"+sprint+"/complete", env.lead, map[string]any{"destination": "new"})
	if status != http.StatusOK {
		t.Fatalf("complete sprint: %d %v", status, body)
	}
	assertSprintOutboxEvent(t, env, "sprint.completed", sprint, project, sprintName)
	assertSprintOutboxEvent(t, env, "sprint.started", sprint, project, sprintName)
}
