package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// MCPTokenScope is the step-up scope of creating an MCP token (KIN-644): a credential, so single use.
const MCPTokenScope = "mcp_token:create" //nolint:gosec // G101: a scope name, not a credential

// MCPTokensHandler serves a user's own MCP tokens (docs/guide/mcp-api.md). The value is in the answer of the
// creation only.
type MCPTokensHandler struct {
	Service *app.MCPTokenService
	// StepUp guards creation; nil refuses it (fail closed).
	StepUp func(scope func(*http.Request) string, next http.Handler) http.Handler
	// ServerURL is the address of the MCP endpoint to give a client, for this request.
	ServerURL func(*http.Request) string
	Logger    *slog.Logger
}

// MCPTokenView is a token as listed; it never carries the value or its hash.
type MCPTokenView struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Mode        string           `json:"mode"`
	AllProjects bool             `json:"allProjects"`
	Projects    []MCPProjectView `json:"projects"`
	CreatedAt   time.Time        `json:"createdAt"`
	LastUsedAt  *time.Time       `json:"lastUsedAt"`
	ExpiresAt   *time.Time       `json:"expiresAt"`
	Hint        string           `json:"hint"`
	Status      string           `json:"status"` // active | expired
}

// MCPProjectView names a selected project.
type MCPProjectView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MCPTokenList is GET /api/mcp/tokens.
type MCPTokenList struct {
	ServerURL string         `json:"serverUrl"`
	Tokens    []MCPTokenView `json:"tokens"`
}

// CreateMCPTokenRequest is POST /api/mcp/tokens.
type CreateMCPTokenRequest struct {
	Name          string   `json:"name"`
	Mode          string   `json:"mode"`
	AllProjects   bool     `json:"allProjects"`
	ProjectIDs    []string `json:"projectIds"`
	ExpiresInDays *int     `json:"expiresInDays"`
}

// CreatedMCPToken answers it.
type CreatedMCPToken struct {
	Token     MCPTokenView `json:"token"`
	Value     string       `json:"value"`
	ServerURL string       `json:"serverUrl"`
}

// Register mounts the routes.
func (h *MCPTokensHandler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/mcp/tokens", h.list)
	mux.HandleFunc("POST /api/mcp/tokens", h.create)
	mux.HandleFunc("DELETE /api/mcp/tokens/{id}", h.revoke)
}

func (h *MCPTokensHandler) view(i app.MCPTokenInfo) MCPTokenView {
	t := i.Token
	v := MCPTokenView{ID: t.ID, Name: t.Name, Mode: string(t.Mode), AllProjects: t.AllProjects, Projects: []MCPProjectView{},
		CreatedAt: t.CreatedAt.UTC(), LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt, Hint: t.Hint, Status: "active"}
	if t.Expired(h.Service.Now()) {
		v.Status = "expired"
	}
	for _, p := range i.Projects {
		v.Projects = append(v.Projects, MCPProjectView(p))
	}
	return v
}

func (h *MCPTokensHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	list, err := h.Service.List(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := MCPTokenList{ServerURL: h.ServerURL(r), Tokens: make([]MCPTokenView, 0, len(list))}
	for _, i := range list {
		out.Tokens = append(out.Tokens, h.view(i))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *MCPTokensHandler) create(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in CreateMCPTokenRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return MCPTokenScope }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.createConfirmed(w, r, p, in)
	})).ServeHTTP(w, r)
}

func (h *MCPTokensHandler) createConfirmed(w http.ResponseWriter, r *http.Request, p auth.Principal, in CreateMCPTokenRequest) {
	value, info, err := h.Service.Create(r.Context(), p, domain.MCPTokenSpec{Name: in.Name, Mode: domain.MCPMode(in.Mode),
		AllProjects: in.AllProjects, ProjectIDs: in.ProjectIDs, ExpiresInDays: in.ExpiresInDays})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, CreatedMCPToken{Token: h.view(info), Value: value, ServerURL: h.ServerURL(r)})
}

func (h *MCPTokensHandler) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.Revoke(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *MCPTokensHandler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	case errors.Is(err, app.ErrMCPTokenLimit):
		httpx.WriteError(w, http.StatusConflict, "token_limit", "too many tokens: revoke one first")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "token not found")
	default:
		if h.Logger != nil {
			h.Logger.Error("MCP tokens", "err", err)
		}
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
