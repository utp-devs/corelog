package internalapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/platform/apperror"
)

const testToken = "test-internal-token-0123456789"

// fakeCommands records the calls and returns the configured errors.
type fakeCommands struct {
	boardCreated bool
	boardErr     error
	workflowErr  error
	seedErr      error
	linkErr      error

	calls []string
}

func (f *fakeCommands) EnsureDefaultBoard(_ context.Context, projectID uuid.UUID) (uuid.UUID, bool, error) {
	f.calls = append(f.calls, "default-board:"+projectID.String())
	return uuid.MustParse("00000000-0000-4000-8000-0000000000b1"), f.boardCreated, f.boardErr
}

func (f *fakeCommands) ProvisionWorkflow(_ context.Context, projectID uuid.UUID, template string) error {
	f.calls = append(f.calls, "workflow:"+projectID.String()+":"+template)
	return f.workflowErr
}

func (f *fakeCommands) SeedOrganizationDefaults(_ context.Context, orgID uuid.UUID) error {
	f.calls = append(f.calls, "seed:"+orgID.String())
	return f.seedErr
}

func (f *fakeCommands) LinkComponentIssues(_ context.Context, projectID, fromID, toID uuid.UUID) error {
	f.calls = append(f.calls, "move:"+projectID.String()+":"+fromID.String()+":"+toID.String())
	return f.linkErr
}

func newRouter(token string, cmds Commands) (*chi.Mux, bool) {
	r := chi.NewRouter()
	mounted := Mount(r, token, cmds)
	return r, mounted
}

func do(t *testing.T, r http.Handler, method, path, token string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not the error envelope: %v (%s)", err, rec.Body.String())
	}
	return body.Error.Code
}

func TestGroupIsNotMountedWithoutToken(t *testing.T) {
	for _, token := range []string{"", "   "} {
		r, mounted := newRouter(token, &fakeCommands{})
		if mounted {
			t.Fatalf("token %q reported as mounted", token)
		}
		for _, path := range []string{"/internal/health", "/internal/projects/x/default-board"} {
			rec := do(t, r, http.MethodGet, path, testToken, "", nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s with token %q: status %d, want 404", path, token, rec.Code)
			}
		}
	}
}

func TestMissingOrWrongTokenIsUnauthorized(t *testing.T) {
	r, _ := newRouter(testToken, &fakeCommands{})
	cases := map[string]string{"missing": "", "wrong": "wrong-token", "prefix": testToken[:10], "longer": testToken + "x"}
	for name, token := range cases {
		rec := do(t, r, http.MethodGet, "/internal/health", token, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s token: status %d, want 401", name, rec.Code)
		}
		if code := errorCode(t, rec); code != "internal.unauthorized" {
			t.Fatalf("%s token: code %q", name, code)
		}
	}
}

func TestHealthReturnsNoContentWithToken(t *testing.T) {
	r, mounted := newRouter(testToken, &fakeCommands{})
	if !mounted {
		t.Fatal("group not mounted")
	}
	rec := do(t, r, http.MethodGet, "/internal/health", testToken, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204", rec.Code)
	}
}

func TestProxiedRequestsAreForbiddenEvenWithToken(t *testing.T) {
	cmds := &fakeCommands{}
	r, _ := newRouter(testToken, cmds)
	rec := do(t, r, http.MethodGet, "/internal/health", testToken, "", map[string]string{"X-Forwarded-For": "203.0.113.9"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if code := errorCode(t, rec); code != "internal.proxied" {
		t.Fatalf("code %q", code)
	}
	// An empty forwarded header is still a forwarded request.
	rec = do(t, r, http.MethodGet, "/internal/health", testToken, "", map[string]string{"X-Forwarded-For": ""})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty X-Forwarded-For: status %d, want 403", rec.Code)
	}
}

func TestDefaultBoardReturnsIDAndCreatedFlag(t *testing.T) {
	projectID := uuid.MustParse("00000000-0000-4000-8000-0000000000a1")
	cmds := &fakeCommands{boardCreated: true}
	r, _ := newRouter(testToken, cmds)
	rec := do(t, r, http.MethodPost, "/internal/projects/"+projectID.String()+"/default-board", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data struct {
			BoardID string `json:"board_id"`
			Created bool   `json:"created"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.BoardID != "00000000-0000-4000-8000-0000000000b1" || !body.Data.Created {
		t.Fatalf("body %+v", body)
	}
	if len(cmds.calls) != 1 || cmds.calls[0] != "default-board:"+projectID.String() {
		t.Fatalf("calls %v", cmds.calls)
	}
}

func TestInvalidIdentifiersAreValidationErrors(t *testing.T) {
	r, _ := newRouter(testToken, &fakeCommands{})
	rec := do(t, r, http.MethodPost, "/internal/projects/not-a-uuid/default-board", testToken, "", nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"field":"projectID"`) {
		t.Fatalf("field detail missing: %s", rec.Body.String())
	}
}

func TestWorkflowBodyIsValidated(t *testing.T) {
	projectID := "00000000-0000-4000-8000-0000000000a1"
	cases := map[string]string{
		"empty template": `{"template":""}`,
		"missing":        `{}`,
		"unknown field":  `{"template":"task_tracking","extra":1}`,
		"not json":       `{"template":`,
		"two documents":  `{"template":"task_tracking"}{}`,
	}
	for name, body := range cases {
		cmds := &fakeCommands{}
		r, _ := newRouter(testToken, cmds)
		rec := do(t, r, http.MethodPost, "/internal/projects/"+projectID+"/workflow", testToken, body, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status %d, want 422", name, rec.Code)
		}
		if len(cmds.calls) != 0 {
			t.Fatalf("%s: command ran despite invalid body: %v", name, cmds.calls)
		}
	}
}

func TestWorkflowDelegatesWithTemplate(t *testing.T) {
	projectID := "00000000-0000-4000-8000-0000000000a1"
	cmds := &fakeCommands{}
	r, _ := newRouter(testToken, cmds)
	rec := do(t, r, http.MethodPost, "/internal/projects/"+projectID+"/workflow", testToken, `{"template":"task_tracking"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(cmds.calls) != 1 || cmds.calls[0] != "workflow:"+projectID+":task_tracking" {
		t.Fatalf("calls %v", cmds.calls)
	}
}

func TestSeedDefaultsDelegates(t *testing.T) {
	orgID := "00000000-0000-4000-8000-0000000000c1"
	cmds := &fakeCommands{}
	r, _ := newRouter(testToken, cmds)
	rec := do(t, r, http.MethodPost, "/internal/organizations/"+orgID+"/seed-defaults", testToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(cmds.calls) != 1 || cmds.calls[0] != "seed:"+orgID {
		t.Fatalf("calls %v", cmds.calls)
	}
}

func TestMoveIssuesValidatesBodyAndDelegates(t *testing.T) {
	projectID := "00000000-0000-4000-8000-0000000000a1"
	fromID := "00000000-0000-4000-8000-0000000000d1"
	toID := "00000000-0000-4000-8000-0000000000d2"
	path := "/internal/projects/" + projectID + "/components/" + fromID + "/move-issues"

	cmds := &fakeCommands{}
	r, _ := newRouter(testToken, cmds)
	for _, body := range []string{`{}`, `{"to_component_id":"nope"}`, `{"to_component_id":"` + uuid.Nil.String() + `"}`} {
		if rec := do(t, r, http.MethodPost, path, testToken, body, nil); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s: status %d, want 422", body, rec.Code)
		}
	}
	if len(cmds.calls) != 0 {
		t.Fatalf("invalid bodies reached the command: %v", cmds.calls)
	}

	rec := do(t, r, http.MethodPost, path, testToken, `{"to_component_id":"`+toID+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(cmds.calls) != 1 || cmds.calls[0] != "move:"+projectID+":"+fromID+":"+toID {
		t.Fatalf("calls %v", cmds.calls)
	}
}

func TestCommandErrorsUseTheEnvelope(t *testing.T) {
	cmds := &fakeCommands{linkErr: apperror.WithCode(apperror.KindValidation, "project.component_move_target", "invalid target")}
	r, _ := newRouter(testToken, cmds)
	path := "/internal/projects/00000000-0000-4000-8000-0000000000a1/components/00000000-0000-4000-8000-0000000000d1/move-issues"
	rec := do(t, r, http.MethodPost, path, testToken, `{"to_component_id":"00000000-0000-4000-8000-0000000000d2"}`, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rec.Code)
	}
	if code := errorCode(t, rec); code != "project.component_move_target" {
		t.Fatalf("code %q", code)
	}

	cmds.seedErr = apperror.Wrap(apperror.KindInternal, "boom", context.Canceled)
	rec = do(t, r, http.MethodPost, "/internal/organizations/00000000-0000-4000-8000-0000000000c1/seed-defaults", testToken, "", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("internal error status %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("internal cause leaked to the response: %s", rec.Body.String())
	}
}
