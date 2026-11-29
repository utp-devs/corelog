package app

import (
	"context"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	issuepostgres "github.com/jhonsferg/corelog/internal/issue/adapter/out/postgres"
	orgdomain "github.com/jhonsferg/corelog/internal/organization/domain"
	"github.com/jhonsferg/corelog/internal/platform/apperror"
	"github.com/jhonsferg/corelog/internal/platform/database"
	"github.com/jhonsferg/corelog/internal/platform/internalapi"
	projectpostgres "github.com/jhonsferg/corelog/internal/project/adapter/out/postgres"
	workflowpostgres "github.com/jhonsferg/corelog/internal/workflow/adapter/out/postgres"
)

// componentLinker is the project use case behind the component merge (ProjectService.LinkComponentIssues).
type componentLinker interface {
	LinkComponentIssues(ctx context.Context, projectID, fromID, toID uuid.UUID) error
}

// internalCommands implements internalapi.Commands with the repositories and use cases of the monolith. Every
// command runs inside one transaction; the domain code is the same one the public endpoints and the
// creation flows use.
type internalCommands struct {
	db       *sqlx.DB
	tx       database.TxManager
	projects *projectpostgres.ProjectRepository
	catalogs *issuepostgres.CatalogRepository
	links    componentLinker
}

// mountInternalAPI registers /internal on the router when INTERNAL_API_TOKEN is set.
func mountInternalAPI(router chi.Router, token string, db *sqlx.DB, links componentLinker) {
	internalapi.Mount(router, token, internalCommands{
		db:       db,
		tx:       database.NewTxManager(db),
		projects: projectpostgres.NewProjectRepository(db).WithWorkflowProvisioner(workflowpostgres.NewProvisioner()),
		catalogs: issuepostgres.NewCatalogRepository(db),
		links:    links,
	})
}

func (c internalCommands) EnsureDefaultBoard(ctx context.Context, projectID uuid.UUID) (uuid.UUID, bool, error) {
	var (
		boardID uuid.UUID
		created bool
	)
	err := c.tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		boardID, created, err = c.projects.EnsureDefaultBoard(ctx, projectID)
		return err
	})
	return boardID, created, err
}

func (c internalCommands) ProvisionWorkflow(ctx context.Context, projectID uuid.UUID, template string) error {
	return c.tx.InTx(ctx, func(ctx context.Context) error {
		stored, err := c.projects.ProjectTemplate(ctx, projectID)
		if err != nil {
			return err
		}
		if stored != template {
			return apperror.WithCode(apperror.KindValidation, "internal.template_mismatch",
				"the template does not match the project template")
		}
		return c.projects.ProvisionProjectWorkflow(ctx, projectID, template)
	})
}

func (c internalCommands) SeedOrganizationDefaults(ctx context.Context, orgID uuid.UUID) error {
	return c.tx.InTx(ctx, func(ctx context.Context) error {
		var exists bool
		if err := database.Executor(ctx, c.db).QueryRowxContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM organizations WHERE id = $1 AND deleted_at IS NULL)`, orgID).Scan(&exists); err != nil {
			return apperror.Wrap(apperror.KindInternal, "failed to read organization", err)
		}
		if !exists {
			return orgdomain.ErrNotFound
		}
		return c.catalogs.SeedDefaults(ctx, orgID)
	})
}

func (c internalCommands) LinkComponentIssues(ctx context.Context, projectID, fromID, toID uuid.UUID) error {
	return c.tx.InTx(ctx, func(ctx context.Context) error {
		return c.links.LinkComponentIssues(ctx, projectID, fromID, toID)
	})
}
