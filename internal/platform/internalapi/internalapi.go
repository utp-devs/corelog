// Package internalapi exposes the commands that extracted services need from the monolith. The routes live
// under /internal on the same HTTP server, are mounted only when INTERNAL_API_TOKEN is set, and are never
// routed by the public gateway. Each command is executed by a Commands implementation that runs it inside
// one transaction with the domain code the monolith already uses.
package internalapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jhonsferg/corelog/internal/platform/apperror"
	"github.com/jhonsferg/corelog/internal/platform/httpresponse"
)

// TokenHeader carries the shared secret of the internal API.
const TokenHeader = "X-Internal-Token"

// Commands is the set of operations exposed under /internal. Implementations own the transaction of each call.
type Commands interface {
	// EnsureDefaultBoard returns the board of the project, creating the default board when it has none.
	EnsureDefaultBoard(ctx context.Context, projectID uuid.UUID) (boardID uuid.UUID, created bool, err error)
	// ProvisionWorkflow gives the project its workflow when it has none. template must be the project template.
	ProvisionWorkflow(ctx context.Context, projectID uuid.UUID, template string) error
	// SeedOrganizationDefaults inserts the default catalogs of the organization, keeping existing rows.
	SeedOrganizationDefaults(ctx context.Context, orgID uuid.UUID) error
	// LinkComponentIssues links the issues of fromID to toID inside the project, keeping the source component.
	LinkComponentIssues(ctx context.Context, projectID, fromID, toID uuid.UUID) error
}

// Mount registers the /internal group on r. With an empty token nothing is registered and the function
// reports false: the routes do not exist at all. It reports true when the group is mounted.
func Mount(r chi.Router, token string, cmds Commands) bool {
	if strings.TrimSpace(token) == "" {
		return false
	}
	h := handler{cmds: cmds}
	r.Route("/internal", func(r chi.Router) {
		r.Use(requireToken(token))
		r.Get("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		r.Post("/projects/{projectID}/default-board", h.defaultBoard)
		r.Post("/projects/{projectID}/workflow", h.workflow)
		r.Post("/organizations/{orgID}/seed-defaults", h.seedDefaults)
		r.Post("/projects/{projectID}/components/{fromID}/move-issues", h.moveIssues)
	})
	return true
}

// requireToken refuses requests that came through a proxy (any X-Forwarded-For header) and requests whose
// X-Internal-Token does not match token. Digests are compared in constant time, so neither the value nor
// its length leaks through timing.
func requireToken(token string) func(http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, proxied := r.Header[http.CanonicalHeaderKey("X-Forwarded-For")]; proxied {
				httpresponse.Error(w, apperror.WithCode(apperror.KindForbidden, "internal.proxied",
					"the internal API is not reachable through a proxy"))
				return
			}
			got := sha256.Sum256([]byte(r.Header.Get(TokenHeader)))
			if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
				httpresponse.Error(w, apperror.WithCode(apperror.KindUnauthorized, "internal.unauthorized",
					"missing or invalid internal token"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type handler struct {
	cmds Commands
}

func (h handler) defaultBoard(w http.ResponseWriter, r *http.Request) {
	projectID, err := uuidParam(r, "projectID")
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	boardID, created, err := h.cmds.EnsureDefaultBoard(r.Context(), projectID)
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	httpresponse.JSON(w, http.StatusOK, map[string]any{"project_id": projectID, "board_id": boardID, "created": created})
}

type workflowRequest struct {
	Template string `json:"template"`
}

func (h handler) workflow(w http.ResponseWriter, r *http.Request) {
	projectID, err := uuidParam(r, "projectID")
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	var body workflowRequest
	if err := decodeBody(r, &body); err != nil {
		httpresponse.Error(w, err)
		return
	}
	if body.Template == "" {
		httpresponse.Error(w, fieldError("template", "template is required"))
		return
	}
	if err := h.cmds.ProvisionWorkflow(r.Context(), projectID, body.Template); err != nil {
		httpresponse.Error(w, err)
		return
	}
	httpresponse.JSON(w, http.StatusOK, map[string]any{"project_id": projectID, "template": body.Template})
}

func (h handler) seedDefaults(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuidParam(r, "orgID")
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	if err := h.cmds.SeedOrganizationDefaults(r.Context(), orgID); err != nil {
		httpresponse.Error(w, err)
		return
	}
	httpresponse.JSON(w, http.StatusOK, map[string]any{"organization_id": orgID})
}

type moveIssuesRequest struct {
	ToComponentID uuid.UUID `json:"to_component_id"`
}

func (h handler) moveIssues(w http.ResponseWriter, r *http.Request) {
	projectID, err := uuidParam(r, "projectID")
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	fromID, err := uuidParam(r, "fromID")
	if err != nil {
		httpresponse.Error(w, err)
		return
	}
	var body moveIssuesRequest
	if err := decodeBody(r, &body); err != nil {
		httpresponse.Error(w, err)
		return
	}
	if body.ToComponentID == uuid.Nil {
		httpresponse.Error(w, fieldError("to_component_id", "to_component_id is required"))
		return
	}
	if err := h.cmds.LinkComponentIssues(r.Context(), projectID, fromID, body.ToComponentID); err != nil {
		httpresponse.Error(w, err)
		return
	}
	httpresponse.JSON(w, http.StatusOK, map[string]any{
		"project_id": projectID, "from_component_id": fromID, "to_component_id": body.ToComponentID,
	})
}

// uuidParam parses a path parameter, answering with a validation error that names it.
func uuidParam(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return uuid.Nil, fieldError(name, name+" must be a UUID")
	}
	return id, nil
}

// decodeBody reads the JSON body strictly: unknown fields and trailing content are refused.
func decodeBody(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return apperror.WithCode(apperror.KindValidation, "internal.invalid_body", "request body must be a JSON object")
	}
	if dec.More() {
		return apperror.WithCode(apperror.KindValidation, "internal.invalid_body", "request body must be a single JSON object")
	}
	return nil
}

func fieldError(field, message string) *apperror.Error {
	return apperror.WithCode(apperror.KindValidation, "internal.invalid_request", "invalid request").
		WithDetails(apperror.FieldError{Field: field, Message: message})
}
