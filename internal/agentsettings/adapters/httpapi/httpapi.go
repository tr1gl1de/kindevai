// Package httpapi serves the agent settings of a project (KIN-425): GET /api/projects/{id}/agent-settings (Owner and
// project admins), POST .../agent-settings/approvals (Owner, behind a dangerous single-use step-up bound to exactly
// what is approved) and POST .../agent-settings/approvals/revoke (Owner; it only narrows, so no step-up).
package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/app"
	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// WidenScope is the step-up scope of approving exactly these lines of the repository file with this hash in the
// project: a grant for one approval never confirms another.
func WidenScope(projectID string, a domain.Approval) string {
	sum := sha256.Sum256([]byte(a.Repository + "\n" + a.Path + "\n" + a.SHA256 + "\n" + strings.Join(a.Allow, "\n")))
	return "agent_settings_widen:" + stepupscope.Target(projectID, hex.EncodeToString(sum[:16]))
}

// Handler serves the routes.
type Handler struct {
	Service *app.Service
	// StepUp guards an approval; nil: approvals are refused (fail closed).
	StepUp StepUpFunc
	Logger *slog.Logger
}

// Register mounts the routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{id}/agent-settings", h.get)
	mux.HandleFunc("POST /api/projects/{id}/agent-settings/approvals", h.approve)
	mux.HandleFunc("POST /api/projects/{id}/agent-settings/approvals/revoke", h.revoke)
}

// Layer is one layer of settings.
type Layer struct {
	Allow        []string `json:"allow"`
	Deny         []string `json:"deny"`
	Ask          []string `json:"ask"`
	CodexSandbox string   `json:"codexSandbox,omitempty"`
	CodexNetwork *bool    `json:"codexNetwork,omitempty"`
}

// File is a repository settings file.
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// RunnerRef names a runner.
type RunnerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DroppedLine is a repository allow line dropped (or kept by the approval) for the current file content.
type DroppedLine struct {
	Line     string      `json:"line"`
	Approved bool        `json:"approved"`
	Secret   bool        `json:"secret"` // masked for a secret: shown, cannot be approved
	Runners  []RunnerRef `json:"runners"`
}

// ApprovalView is the repository file's approval; stale: the file has changed since, so it applies nowhere.
type ApprovalView struct {
	Path   string    `json:"path"`
	SHA256 string    `json:"sha256"`
	Allow  []string  `json:"allow"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Stale  bool      `json:"stale"`
}

// Repository is one repository's settings.
type Repository struct {
	Repository string        `json:"repository"`
	Files      []File        `json:"files"`
	Repo       Layer         `json:"repo"`
	Dropped    []DroppedLine `json:"dropped"`
	Approval   *ApprovalView `json:"approval"`
	More       int           `json:"more"`
	// Mode is the permission mode of the newest run (safe, read-only, bypass; "" unknown): approvals apply only in safe.
	Mode   string    `json:"mode"`
	SeenAt time.Time `json:"seenAt"`
}

// Runner is a runner's machine layer.
type Runner struct {
	RunnerRef
	Machine Layer     `json:"machine"`
	SeenAt  time.Time `json:"seenAt"`
}

// View is GET's answer.
type View struct {
	CanApprove   bool         `json:"canApprove"`
	Repositories []Repository `json:"repositories"`
	Runners      []Runner     `json:"runners"`
}

// ApproveRequest is the body of POST .../approvals.
type ApproveRequest struct {
	Repository string   `json:"repository"`
	Path       string   `json:"path"`
	SHA256     string   `json:"sha256"`
	Allow      []string `json:"allow"`
}

// RevokeRequest is the body of POST .../approvals/revoke.
type RevokeRequest struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func layer(l domain.Layer) Layer {
	return Layer{Allow: nonNil(l.Allow), Deny: nonNil(l.Deny), Ask: nonNil(l.Ask), CodexSandbox: l.CodexSandbox, CodexNetwork: l.CodexNetwork}
}

func view(v app.View) View {
	ref := func(id string) RunnerRef {
		name := v.RunnerNames[id]
		if name == "" {
			name = id
		}
		return RunnerRef{ID: id, Name: name}
	}
	out := View{CanApprove: v.CanApprove, Repositories: []Repository{}, Runners: []Runner{}}
	for _, r := range v.Repositories {
		x := Repository{Repository: r.Repository, Files: []File{}, Repo: layer(r.Repo), Dropped: []DroppedLine{}, More: r.More,
			Mode: r.Mode, SeenAt: r.SeenAt}
		for _, f := range r.Files {
			x.Files = append(x.Files, File(f))
		}
		for _, d := range r.Dropped {
			l := DroppedLine{Line: d.Line, Approved: d.Approved, Secret: d.Secret, Runners: []RunnerRef{}}
			for _, id := range d.Runners {
				l.Runners = append(l.Runners, ref(id))
			}
			x.Dropped = append(x.Dropped, l)
		}
		if a := r.Approval; a != nil {
			x.Approval = &ApprovalView{Path: a.Path, SHA256: a.SHA256, Allow: nonNil(a.Allow), By: a.By, At: a.At, Stale: r.Stale}
		}
		out.Repositories = append(out.Repositories, x)
	}
	for _, r := range v.Runners {
		out.Runners = append(out.Runners, Runner{RunnerRef: ref(r.RunnerID), Machine: layer(r.Machine), SeenAt: r.SeenAt})
	}
	return out
}

func actor(w http.ResponseWriter, r *http.Request) (app.Actor, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return app.Actor{}, false
	}
	return app.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}, true
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrStaleHash):
		httpx.WriteError(w, http.StatusConflict, "settings_changed", "the repository's settings file has changed")
	case errors.Is(err, domain.ErrNotDropped):
		httpx.WriteError(w, http.StatusConflict, "line_not_dropped", "a line is not one the runners dropped from this file")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		logger := h.Logger
		if logger == nil {
			logger = slog.New(slog.DiscardHandler)
		}
		logger.Error("agent settings API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func (h *Handler) write(w http.ResponseWriter, r *http.Request, a app.Actor, id string) {
	v, err := h.Service.View(r.Context(), a, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, view(v))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if a, ok := actor(w, r); ok {
		h.write(w, r, a, r.PathValue("id"))
	}
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in ApproveRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	req := app.ApproveRequest(in)
	ap, err := h.Service.CheckApprove(r.Context(), a, id, req) // before the step-up: a refusal keeps the grant
	if err != nil {
		h.fail(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return WidenScope(id, ap) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h.Service.Approve(r.Context(), a, id, req); err != nil {
			h.fail(w, err)
			return
		}
		h.write(w, r, a, id)
	})).ServeHTTP(w, r)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in RevokeRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if err := h.Service.Revoke(r.Context(), a, id, in.Repository, in.Path); err != nil {
		h.fail(w, err)
		return
	}
	h.write(w, r, a, id)
}
