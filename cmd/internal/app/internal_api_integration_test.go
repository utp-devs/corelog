package app

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	issuepostgres "github.com/jhonsferg/corelog/internal/issue/adapter/out/postgres"
	"github.com/jhonsferg/corelog/internal/platform/apperror"
	"github.com/jhonsferg/corelog/internal/platform/database"
	"github.com/jhonsferg/corelog/internal/platform/database/testdb"
	projectpostgres "github.com/jhonsferg/corelog/internal/project/adapter/out/postgres"
	projectusecase "github.com/jhonsferg/corelog/internal/project/application/usecase"
	"github.com/jhonsferg/corelog/internal/project/domain"
	workflowpostgres "github.com/jhonsferg/corelog/internal/workflow/adapter/out/postgres"
)

// internalTestOrg is the organization migration 000024 creates.
const internalTestOrg = "00000000-0000-4000-8000-000000000002"

// internalOwnerOrgs lets every user create projects in every organization.
type internalOwnerOrgs struct{}

func (internalOwnerOrgs) MemberRole(context.Context, uuid.UUID, uuid.UUID) (string, bool, error) {
	return domain.OrgRoleOwner, true, nil
}

func (internalOwnerOrgs) ProjectCreationPolicy(context.Context, uuid.UUID) (string, string, error) {
	return domain.CreationPolicyMembers, "open", nil
}

// internalFixture wires the monolith repositories the way buildApp does.
type internalFixture struct {
	db       *sqlx.DB
	creation *projectusecase.ProjectService // the real creation flow (with the workflow provisioner)
	cmds     internalCommands
	leadID   uuid.UUID
}

func newInternalFixture(t *testing.T) internalFixture {
	t.Helper()
	db := testdb.New(t)
	ctx := context.Background()
	lead := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, name, display_name, email, password_hash, role) VALUES ($1, 'Lead', 'Lead', $2, 'x', 'user')`,
		lead, lead.String()+"@example.test"); err != nil {
		t.Fatal(err)
	}
	projects := projectpostgres.NewProjectRepository(db).WithWorkflowProvisioner(workflowpostgres.NewProvisioner())
	catalog := projectpostgres.NewCatalogRepository(db)
	service := projectusecase.NewProjectService(projects, projectpostgres.NewMemberRepository(db), internalOwnerOrgs{}, catalog)
	return internalFixture{
		db:       db,
		creation: service,
		leadID:   lead,
		cmds: internalCommands{
			db:       db,
			tx:       database.NewTxManager(db),
			projects: projects,
			catalogs: issuepostgres.NewCatalogRepository(db),
			links:    service,
		},
	}
}

// createProject runs the real creation flow and returns the project id.
func (f internalFixture) createProject(t *testing.T, key string, projectType domain.ProjectType) uuid.UUID {
	t.Helper()
	p, err := f.creation.Create(context.Background(), f.leadID, uuid.MustParse(internalTestOrg), key, key+" project", "", projectType, "")
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

// boardSnapshot describes the boards of a project without ids and timestamps.
func boardSnapshot(t *testing.T, db *sqlx.DB, projectID uuid.UUID) []string {
	t.Helper()
	var rows []string
	err := db.Select(&rows, `
		SELECT b.name || '|' || b.type || '|' || b.config::text || '|' || b.is_default::text || '|' ||
		       COALESCE(string_agg(c.name || ':' || c.status::text || ':' || c.position::text || ':' || COALESCE(c.wip_limit::text, '-'),
		                           ',' ORDER BY c.position), '')
		FROM boards b LEFT JOIN board_columns c ON c.board_id = b.id
		WHERE b.project_id = $1
		GROUP BY b.id, b.name, b.type, b.config, b.is_default
		ORDER BY b.name`, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// workflowSnapshot describes the workflow definition and the board columns bound to statuses.
func workflowSnapshot(t *testing.T, db *sqlx.DB, projectID uuid.UUID) []string {
	t.Helper()
	var rows []string
	if err := db.Select(&rows, `SELECT definition::text || '|' || version::text FROM workflows WHERE project_id = $1`, projectID); err != nil {
		t.Fatal(err)
	}
	var bound int
	if err := db.Get(&bound, `
		SELECT count(*) FROM board_column_statuses bcs
		JOIN board_columns c ON c.id = bcs.column_id JOIN boards b ON b.id = c.board_id
		WHERE b.project_id = $1`, projectID); err != nil {
		t.Fatal(err)
	}
	return append(rows, fmt.Sprintf("bound=%d", bound))
}

func countRows(t *testing.T, db *sqlx.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Get(&n, query, args...); err != nil {
		t.Fatal(err)
	}
	return n
}

func equalSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInternalDefaultBoardMatchesCreationFlow(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()

	created := f.createProject(t, "CREA", domain.ProjectTypeScrum)
	want := boardSnapshot(t, f.db, created)
	if len(want) != 1 {
		t.Fatalf("creation flow produced %d boards, want 1", len(want))
	}

	// Same creation path without the board: the project exists, its default board is removed.
	bare := f.createProject(t, "BARE", domain.ProjectTypeScrum)
	if _, err := f.db.Exec(`DELETE FROM boards WHERE project_id = $1`, bare); err != nil {
		t.Fatal(err)
	}
	if got := boardSnapshot(t, f.db, bare); len(got) != 0 {
		t.Fatalf("precondition: boards still present: %v", got)
	}

	boardID, createdNow, err := f.cmds.EnsureDefaultBoard(ctx, bare)
	if err != nil {
		t.Fatal(err)
	}
	if !createdNow {
		t.Fatal("first call should create the board")
	}
	if got := boardSnapshot(t, f.db, bare); !equalSlices(got, want) {
		t.Fatalf("command board differs from creation flow:\n got %v\nwant %v", got, want)
	}
	if n := countRows(t, f.db, `SELECT count(*) FROM boards WHERE id = $1 AND project_id = $2`, boardID, bare); n != 1 {
		t.Fatalf("returned board id does not belong to the project")
	}

	// Idempotent: the second call is a no-op that returns the same board.
	again, createdAgain, err := f.cmds.EnsureDefaultBoard(ctx, bare)
	if err != nil {
		t.Fatal(err)
	}
	if again != boardID || createdAgain {
		t.Fatalf("second call: id %v created %v, want %v false", again, createdAgain, boardID)
	}
	if got := boardSnapshot(t, f.db, bare); !equalSlices(got, want) {
		t.Fatalf("second call changed the board: %v", got)
	}
}

func TestInternalDefaultBoardRollsBackOnFailure(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()
	bare := f.createProject(t, "ROLL", domain.ProjectTypeKanban)
	if _, err := f.db.Exec(`DELETE FROM boards WHERE project_id = $1`, bare); err != nil {
		t.Fatal(err)
	}
	// Fail the column insert, which runs after the board row is written inside the transaction.
	if _, err := f.db.Exec(`
		CREATE FUNCTION internal_fail_column() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected column failure'; END $$;
		CREATE TRIGGER internal_fail_column BEFORE INSERT ON board_columns
		FOR EACH ROW EXECUTE FUNCTION internal_fail_column();`); err != nil {
		t.Fatal(err)
	}

	if _, _, err := f.cmds.EnsureDefaultBoard(ctx, bare); err == nil {
		t.Fatal("expected the injected failure")
	}
	if n := countRows(t, f.db, `SELECT count(*) FROM boards WHERE project_id = $1`, bare); n != 0 {
		t.Fatalf("board row survived the rollback: %d", n)
	}
}

func TestInternalDefaultBoardUnknownProject(t *testing.T) {
	f := newInternalFixture(t)
	_, _, err := f.cmds.EnsureDefaultBoard(context.Background(), uuid.New())
	if apperror.KindOf(err) != apperror.KindNotFound {
		t.Fatalf("unknown project: %v, want not found", err)
	}
}

func TestInternalWorkflowMatchesCreationFlow(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()

	created := f.createProject(t, "WFCR", domain.ProjectTypeScrum)
	want := workflowSnapshot(t, f.db, created)
	if n := countRows(t, f.db, `SELECT count(*) FROM workflows WHERE project_id = $1`, created); n != 1 {
		t.Fatalf("creation flow produced %d workflows, want 1", n)
	}
	var template string
	if err := f.db.Get(&template, `SELECT template FROM projects WHERE id = $1`, created); err != nil {
		t.Fatal(err)
	}

	// The same project without a workflow: a repository without provisioner creates the project and its board.
	noWorkflow := projectusecase.NewProjectService(projectpostgres.NewProjectRepository(f.db),
		projectpostgres.NewMemberRepository(f.db), internalOwnerOrgs{})
	p, err := noWorkflow.Create(ctx, f.leadID, uuid.MustParse(internalTestOrg), "WFBARE", "bare", "", domain.ProjectTypeScrum, "")
	if err != nil {
		t.Fatal(err)
	}
	bare := p.ID
	if n := countRows(t, f.db, `SELECT count(*) FROM workflows WHERE project_id = $1`, bare); n != 0 {
		t.Fatalf("precondition: bare project already has a workflow")
	}

	if err := f.cmds.ProvisionWorkflow(ctx, bare, template); err != nil {
		t.Fatal(err)
	}
	if got := workflowSnapshot(t, f.db, bare); !equalSlices(got, want) {
		t.Fatalf("command workflow differs from creation flow:\n got %v\nwant %v", got, want)
	}

	// Idempotent.
	if err := f.cmds.ProvisionWorkflow(ctx, bare, template); err != nil {
		t.Fatal(err)
	}
	if got := workflowSnapshot(t, f.db, bare); !equalSlices(got, want) {
		t.Fatalf("second call changed the workflow: %v", got)
	}
}

func TestInternalWorkflowRejectsTemplateMismatch(t *testing.T) {
	f := newInternalFixture(t)
	project := f.createProject(t, "WFMIS", domain.ProjectTypeScrum)
	err := f.cmds.ProvisionWorkflow(context.Background(), project, "no_such_template")
	if apperror.CodeOf(err) != "internal.template_mismatch" {
		t.Fatalf("mismatch: %v", err)
	}
	if apperror.KindOf(err) != apperror.KindValidation {
		t.Fatalf("mismatch kind %v, want validation", apperror.KindOf(err))
	}
}

func TestInternalSeedDefaultsMatchesOrganizationCreation(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()
	seeded := uuid.New()
	reference := uuid.New()
	for _, org := range []uuid.UUID{seeded, reference} {
		if _, err := f.db.Exec(`INSERT INTO organizations (id, slug, name) VALUES ($1, $2, 'Org')`, org, org.String()[:8]); err != nil {
			t.Fatal(err)
		}
	}
	// Organization creation seeds through the catalog repository; the reference org does the same call.
	if err := issuepostgres.NewCatalogRepository(f.db).SeedDefaults(ctx, reference); err != nil {
		t.Fatal(err)
	}
	if err := f.cmds.SeedOrganizationDefaults(ctx, seeded); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"issue_types", "priorities", "resolutions"} {
		var want, got []string
		q := `SELECT name FROM ` + table + ` WHERE organization_id = $1 ORDER BY name`
		if err := f.db.Select(&want, q, reference); err != nil {
			t.Fatal(err)
		}
		if err := f.db.Select(&got, q, seeded); err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 || !equalSlices(got, want) {
			t.Fatalf("%s: seeded %v, reference %v", table, got, want)
		}
	}

	// Idempotent: existing rows are kept, nothing is duplicated.
	before := countRows(t, f.db, `SELECT count(*) FROM priorities WHERE organization_id = $1`, seeded)
	if err := f.cmds.SeedOrganizationDefaults(ctx, seeded); err != nil {
		t.Fatal(err)
	}
	if after := countRows(t, f.db, `SELECT count(*) FROM priorities WHERE organization_id = $1`, seeded); after != before {
		t.Fatalf("second seed changed priorities: %d -> %d", before, after)
	}
}

func TestInternalSeedDefaultsUnknownOrganization(t *testing.T) {
	f := newInternalFixture(t)
	err := f.cmds.SeedOrganizationDefaults(context.Background(), uuid.New())
	if apperror.CodeOf(err) != "org.not_found" {
		t.Fatalf("unknown organization: %v", err)
	}
}

func TestInternalSeedDefaultsRollsBackOnFailure(t *testing.T) {
	f := newInternalFixture(t)
	org := uuid.New()
	if _, err := f.db.Exec(`INSERT INTO organizations (id, slug, name) VALUES ($1, $2, 'Org')`, org, org.String()[:8]); err != nil {
		t.Fatal(err)
	}
	// Fail the second catalog table: the issue types written before it must be rolled back.
	if _, err := f.db.Exec(`
		CREATE FUNCTION internal_fail_priority() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected priority failure'; END $$;
		CREATE TRIGGER internal_fail_priority BEFORE INSERT ON priorities
		FOR EACH ROW EXECUTE FUNCTION internal_fail_priority();`); err != nil {
		t.Fatal(err)
	}
	err := f.cmds.SeedOrganizationDefaults(context.Background(), org)
	if err == nil {
		t.Fatal("expected the injected failure")
	}
	if n := countRows(t, f.db, `SELECT count(*) FROM issue_types WHERE organization_id = $1`, org); n != 0 {
		t.Fatalf("issue types survived the rollback: %d", n)
	}
}

func TestInternalMoveIssuesMatchesComponentMerge(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()
	project := f.createProject(t, "MOVE", domain.ProjectTypeKanban)
	from, to := uuid.New(), uuid.New()
	if _, err := f.db.Exec(`INSERT INTO components (id, project_id, name) VALUES ($1, $2, 'From'), ($3, $2, 'To')`, from, project, to); err != nil {
		t.Fatal(err)
	}
	issueA, issueB := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{issueA, issueB} {
		if _, err := f.db.Exec(`INSERT INTO issues (id, project_id, summary, description, status, priority, reporter_id, key_number, issue_type_id, priority_id, status_id)
			SELECT $1, $2, 'Card', '', 'open', 'medium', $3,
			       (SELECT COALESCE(max(key_number), 0) + 1 FROM issues WHERE project_id = $2),
			       (SELECT it.id FROM issue_types it WHERE it.organization_id = $4 AND it.is_default),
			       (SELECT pr.id FROM priorities pr WHERE pr.organization_id = $4 AND pr.is_default),
			       (SELECT s.id FROM statuses s WHERE s.organization_id = $4 AND s.category = 'todo' LIMIT 1)`,
			id, project, f.leadID, internalTestOrg); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO issue_components (issue_id, component_id) VALUES ($1, $3), ($2, $3), ($1, $4)`, issueA, issueB, from, to); err != nil {
		t.Fatal(err)
	}

	pairs := func() []string {
		var rows []string
		if err := f.db.Select(&rows, `SELECT issue_id::text || '>' || component_id::text FROM issue_components
			WHERE component_id IN ($1, $2) ORDER BY 1`, from, to); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	// Merge semantics: after the step every issue of from is also linked to to, and the links of from stay.
	wantRows := []string{
		issueA.String() + ">" + from.String(), issueA.String() + ">" + to.String(),
		issueB.String() + ">" + from.String(), issueB.String() + ">" + to.String(),
	}
	sort.Strings(wantRows)
	if err := f.cmds.LinkComponentIssues(ctx, project, from, to); err != nil {
		t.Fatal(err)
	}
	if got := pairs(); !equalSlices(got, wantRows) {
		t.Fatalf("command rows differ from the merge semantics:\n got %v\nwant %v", got, wantRows)
	}
	// The source component is kept (the merge would delete it; this command only re-points issues).
	if n := countRows(t, f.db, `SELECT count(*) FROM components WHERE id = $1 AND deleted_at IS NULL`, from); n != 1 {
		t.Fatal("source component was deleted")
	}

	// Idempotent.
	if err := f.cmds.LinkComponentIssues(ctx, project, from, to); err != nil {
		t.Fatal(err)
	}
	if got := pairs(); !equalSlices(got, wantRows) {
		t.Fatalf("second call changed the links: %v", got)
	}
}

func TestInternalMoveIssuesTargetValidation(t *testing.T) {
	f := newInternalFixture(t)
	ctx := context.Background()
	project := f.createProject(t, "MVAL", domain.ProjectTypeKanban)
	from := uuid.New()
	if _, err := f.db.Exec(`INSERT INTO components (id, project_id, name) VALUES ($1, $2, 'From')`, from, project); err != nil {
		t.Fatal(err)
	}
	if code := apperror.CodeOf(f.cmds.LinkComponentIssues(ctx, project, from, from)); code != domain.ErrComponentMoveTarget.Code {
		t.Fatalf("same component: code %q", code)
	}
	if code := apperror.CodeOf(f.cmds.LinkComponentIssues(ctx, project, from, uuid.New())); code != domain.ErrComponentMoveTarget.Code {
		t.Fatalf("missing target: code %q", code)
	}
	if code := apperror.CodeOf(f.cmds.LinkComponentIssues(ctx, project, uuid.New(), from)); code == "" {
		t.Fatal("missing source must fail")
	}
}
