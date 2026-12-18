// Package httpapi exposes the runners context: Owner management under /api/runners and the public, rate-limited
// enrollment endpoint a runner calls with its one-time token. Tokens travel only in JSON bodies, never in URLs.
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// EnrollPath is the public enrollment endpoint; the identity middleware lets it through without a session.
const EnrollPath = protocol.EnrollPath

// Handler serves the runners API.
type Handler struct {
	Service *app.Service
	Limiter *ratelimit.Limiter // enrollment attempts per client address
	Logger  *slog.Logger
	// Telemetry adds liveness and capabilities to runner views and serves the Storage Overview (KIN-20).
	Telemetry *app.Telemetry
	// Usage adds CLI usage limits to runner views and serves the usage endpoints (KIN-142).
	Usage *app.Usage
	// Mirrors serves the runner's repository mirrors and their prune (KIN-168); StepUp guards the prune (nil: refused).
	Mirrors *app.Mirrors
	StepUp  StepUpFunc
	// Metrics serves the runners' node metrics (KIN-209).
	Metrics *app.NodeMetrics
	// CLIs holds the runners' AI CLI sign-in status (KIN-281); nil: unknown for every runner.
	CLIs *app.CLIStatuses
	// Version is the Control Plane's release: runner agents are compared with it (KIN-231).
	Version string
	// Install fills the install command shown with a new enrollment token (KIN-266).
	Install app.InstallInfo
	// AgentUpdates updates runner agents from the panel (KIN-232); StepUp guards it (nil: refused).
	AgentUpdates *app.AgentUpdates
	// CLIInstalls installs AI CLIs on runners from the panel (KIN-290); StepUp guards it (nil: refused).
	CLIInstalls *app.CLIInstalls
}

// TokenView is an enrollment token as listed for the Owner (never the token or its hash).
type TokenView struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	RunnerID  string    `json:"runnerId,omitempty"`
}

// CreateTokenResult carries the token, shown to the Owner once.
type CreateTokenResult struct {
	EnrollmentToken TokenView   `json:"enrollmentToken"`
	Token           string      `json:"token"`
	Install         InstallView `json:"install"`
}

// InstallView fills the install command (app.InstallInfo, KIN-266).
type InstallView struct {
	Server      string `json:"server"`      // "": no --public-url, use the address of the browser
	Version     string `json:"version"`     // "": a dev build, the latest release is installed
	CIWorkloads bool   `json:"ciWorkloads"` // that release's installer knows --ci-workloads
}

// ProjectRef is a project a runner may execute.
type ProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RunnerView is a runner as the Owner sees it.
type RunnerView struct {
	ID          string       `json:"id"`
	Status      string       `json:"status"`
	Fingerprint string       `json:"fingerprint"`
	PublicKey   string       `json:"publicKey"`
	Hostname    string       `json:"hostname"`
	OS          string       `json:"os"`
	Arch        string       `json:"arch"`
	Version     string       `json:"version"`
	EnrolledAt  time.Time    `json:"enrolledAt"`
	ApprovedAt  *time.Time   `json:"approvedAt"`
	DisabledAt  *time.Time   `json:"disabledAt"`
	RevokedAt   *time.Time   `json:"revokedAt"`
	LastSeenAt  *time.Time   `json:"lastSeenAt"`
	Projects    []ProjectRef `json:"projects"`
	// KIN-20 telemetry: never_connected, online or unreachable (3 missed heartbeats); capabilities as reported.
	Availability    string            `json:"availability"`
	LastHeartbeatAt *time.Time        `json:"lastHeartbeatAt"`
	Capabilities    *CapabilitiesView `json:"capabilities"`
	// KIN-116: the Owner's parallel-step limit (null: the runner's --max-parallel-steps applies) and the limit the
	// scheduler applies, the lower of it and the runner's reported flag (0: no limit).
	MaxParallelSteps          *int `json:"maxParallelSteps"`
	EffectiveMaxParallelSteps int  `json:"effectiveMaxParallelSteps"`
	// ParallelStepsCeiling is the highest limit the Owner can set (KIN-537).
	ParallelStepsCeiling int `json:"parallelStepsCeiling"`
	// KIN-142: the latest CLI usage-limit snapshot per CLI (empty when none was reported).
	Usage []UsageSnapshotView `json:"usage"`
	// KIN-231: the agent release the runner reported on its last connect (else the one it enrolled with), how it
	// compares with the Control Plane's (current, outdated, newer, unknown) and the Control Plane's own version.
	AgentVersion        string `json:"agentVersion"`
	AgentStatus         string `json:"agentStatus"`
	ControlPlaneVersion string `json:"controlPlaneVersion"`
	// KIN-257: the agent update requested and not reported yet (null: none); a second one is refused meanwhile.
	AgentUpdatePending *AgentUpdatePendingView `json:"agentUpdatePending"`
	// KIN-281: each AI CLI: installed, version, signed in or not, and how to sign in on this machine.
	CLIs []CLIStatusView `json:"clis"`
	// KIN-290: the runner's latest CLI install asked for from the panel in the last day (null: none).
	CLIInstall *CLIInstallView `json:"cliInstall"`
}

// MaxParallelStepsRequest is the body of PUT /api/runners/{id}/max-parallel-steps: 1..64, or null to use the
// runner's own --max-parallel-steps (KIN-116).
type MaxParallelStepsRequest struct {
	MaxParallelSteps *int `json:"maxParallelSteps"`
}

// ProjectsRequest is the body of approve and PUT projects: the explicit, non-empty list of project ids.
type ProjectsRequest struct {
	ProjectIDs []string `json:"projectIds"`
}

// EnrollRequest is the body of POST /api/runners/enroll (shared wire message, see internal/protocol).
type EnrollRequest = protocol.EnrollRequest

// EnrollResult is the runner's registration: 201 when created, 200 for a retry of the same enrollment.
type EnrollResult = protocol.EnrollResult

// Register mounts the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("POST "+EnrollPath, h.enroll)
	mux.HandleFunc("GET /api/runners/enrollment-tokens", h.listTokens)
	mux.HandleFunc("POST /api/runners/enrollment-tokens", h.guarded(func(*http.Request) string { return EnrollmentTokenScope },
		func(_ context.Context, p auth.Principal, _ string) error { return h.Service.CheckOwner(p) }, h.createToken))
	mux.HandleFunc("POST /api/runners/enrollment-tokens/{id}/revoke", h.guarded(func(r *http.Request) string {
		return EnrollmentTokenRevokeScope(r.PathValue("id"))
	}, h.Service.CheckRevokeToken, h.revokeToken))
	mux.HandleFunc("GET /api/runners", h.list)
	mux.HandleFunc("GET /api/runners/{id}", h.get)
	mux.HandleFunc("POST /api/runners/{id}/approve", h.withProjects(h.Service.CheckApprove, ApproveScope, h.Service.Approve))
	mux.HandleFunc("PUT /api/runners/{id}/projects", h.withProjects(h.Service.CheckSetProjects, ProjectsScope, h.Service.SetProjects))
	mux.HandleFunc("PUT /api/runners/{id}/max-parallel-steps", h.setMaxParallelSteps)
	mux.HandleFunc("POST /api/runners/{id}/disable", h.action(h.Service.Disable))
	mux.HandleFunc("POST /api/runners/{id}/enable", h.action(h.Service.Enable))
	mux.HandleFunc("POST /api/runners/{id}/revoke", h.guarded(func(r *http.Request) string { return RevokeScope(r.PathValue("id")) },
		h.Service.CheckRevoke, h.action(h.Service.Revoke)))
	if h.Usage != nil {
		mux.HandleFunc("GET /api/runners/{id}/usage", h.runnerUsage)
		mux.HandleFunc("POST /api/runners/{id}/usage/refresh", h.refreshUsage)
	}
	if h.Mirrors != nil {
		mux.HandleFunc("GET /api/runners/{id}/mirrors", h.runnerMirrors)
		mux.HandleFunc("POST /api/runners/{id}/mirrors/prune", h.pruneMirrors)
	}
	if h.Metrics != nil {
		mux.HandleFunc("GET /api/runners/{id}/metrics", h.runnerMetrics)
	}
	if h.AgentUpdates != nil {
		mux.HandleFunc("POST /api/runners/{id}/agent-update", h.agentUpdate)
		mux.HandleFunc("POST /api/runners/agent-update", h.agentUpdateBulk)
	}
	if h.CLIInstalls != nil {
		mux.HandleFunc("POST /api/runners/{id}/clis/{cli}/install", h.installCLI)
	}
	if h.Telemetry != nil {
		mux.HandleFunc("GET /api/storage/overview", h.storageOverview)
		mux.HandleFunc("GET /api/storage/machines/{id}", h.storageMachine)
	}
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

// principal returns the caller; the identity middleware already rejects anonymous calls, this is defence in depth.
func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	gone := func(code, msg string) { httpx.WriteError(w, http.StatusGone, code, msg) }
	switch {
	case errors.Is(err, protocol.ErrAgentUpdateRequired): // KIN-231
		httpx.WriteError(w, http.StatusConflict, "agent_update_required",
			"the runner's agent does not support this yet; update the agent on the server first")
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "runner or enrollment token not found")
	case errors.Is(err, domain.ErrInvalidTransition):
		httpx.WriteError(w, http.StatusConflict, "invalid_transition", "the runner's status does not allow this action")
	case errors.Is(err, domain.ErrKeyEnrolled):
		httpx.WriteError(w, http.StatusConflict, "key_enrolled", "this public key is already enrolled; generate a new key")
	case errors.Is(err, domain.ErrTokenInvalid):
		httpx.WriteError(w, http.StatusUnauthorized, "token_invalid", "invalid enrollment token")
	case errors.Is(err, domain.ErrTokenUsed):
		gone("token_used", "enrollment token already used")
	case errors.Is(err, domain.ErrTokenExpired):
		gone("token_expired", "enrollment token expired")
	case errors.Is(err, domain.ErrTokenRevoked):
		gone("token_revoked", "enrollment token revoked")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("runners API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func tokenView(v app.TokenView) TokenView {
	return TokenView{ID: v.Token.ID, State: string(v.State), CreatedAt: v.Token.CreatedAt, ExpiresAt: v.Token.ExpiresAt,
		RunnerID: v.Token.RunnerID}
}

func runnerView(v app.RunnerView) RunnerView {
	r := v.Runner
	out := RunnerView{ID: r.ID, Status: string(r.Status), Fingerprint: r.Fingerprint, PublicKey: r.PublicKey.String(),
		Hostname: r.Metadata.Hostname, OS: r.Metadata.OS, Arch: r.Metadata.Arch, Version: r.Metadata.Version,
		EnrolledAt: r.EnrolledAt, ApprovedAt: r.ApprovedAt, DisabledAt: r.DisabledAt, RevokedAt: r.RevokedAt,
		LastSeenAt: r.LastSeenAt, Projects: make([]ProjectRef, 0, len(v.Projects))}
	for _, p := range v.Projects {
		out.Projects = append(out.Projects, ProjectRef(p))
	}
	if n := r.MaxParallelSteps; n > 0 {
		out.MaxParallelSteps = &n
	}
	out.EffectiveMaxParallelSteps = r.MaxParallelSteps
	return out
}

func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	tok, plain, err := h.Service.CreateToken(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusCreated, CreateTokenResult{
		EnrollmentToken: tokenView(app.TokenView{Token: tok, State: domain.TokenPending}), Token: plain,
		Install: InstallView(h.Install)})
}

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	ts, err := h.Service.ListTokens(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]TokenView, 0, len(ts))
	for _, t := range ts {
		out = append(out, tokenView(t))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.RevokeToken(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	vs, err := h.Service.List(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]RunnerView, 0, len(vs))
	pr, us, pu, in := h.presence(r.Context()), h.usage(r.Context()), h.pendingUpdates(r.Context()), h.cliInstalls(r.Context(), "")
	for _, v := range vs {
		out = append(out, withCLIInstall(h.withCLIs(withPendingUpdate(withUsage(h.withPresence(runnerView(v), pr), us), pu)), in))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, h.decorate(r.Context(), runnerView(v)))
}

type (
	projectsOp func(ctx context.Context, actor auth.Principal, id string, projectIDs []string) (app.RunnerView, error)
	runnerOp   func(ctx context.Context, actor auth.Principal, id string) (app.RunnerView, error)
)

// withProjects decodes the projects, refuses what check refuses, then runs op after a fresh step-up for scope of the
// runner (KIN-441: approving a runner and changing its projects are dangerous).
func (h *Handler) withProjects(check func(context.Context, auth.Principal, string, []string) error, scope func(string) string,
	op projectsOp) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if !p.Owner { // answer 403 before looking at the body
			h.fail(w, domain.ErrForbidden)
			return
		}
		var in ProjectsRequest
		if !httpx.DecodeJSON(w, r, &in) {
			return
		}
		id := r.PathValue("id")
		if err := check(r.Context(), p, id, in.ProjectIDs); err != nil {
			h.fail(w, err)
			return
		}
		h.confirm(w, r, scope(id), func(w http.ResponseWriter, r *http.Request) {
			v, err := op(r.Context(), p, id, in.ProjectIDs)
			if err != nil {
				h.fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, h.decorate(r.Context(), runnerView(v)))
		})
	}
}

// setMaxParallelSteps sets or clears the Owner's parallel-step limit of a runner (KIN-116).
func (h *Handler) setMaxParallelSteps(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !p.Owner { // answer 403 before looking at the body
		h.fail(w, domain.ErrForbidden)
		return
	}
	var in MaxParallelStepsRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	n := 0
	if in.MaxParallelSteps != nil {
		if n = *in.MaxParallelSteps; n < 1 { // 0 would read as "cleared": clearing is null
			h.fail(w, &domain.ValidationError{Field: "maxParallelSteps", Code: "out_of_range"})
			return
		}
	}
	v, err := h.Service.SetMaxParallelSteps(r.Context(), p, r.PathValue("id"), n)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, h.decorate(r.Context(), runnerView(v)))
}

func (h *Handler) action(op runnerOp) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		v, err := op(r.Context(), p, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, h.decorate(r.Context(), runnerView(v)))
	}
}

// enroll is public: the runner has no session, only the one-time token. Every attempt counts against the client
// address, so guessing tokens is bounded (and 256 random bits make it hopeless anyway).
func (h *Handler) enroll(w http.ResponseWriter, r *http.Request) {
	client := httpx.ClientIP(r)
	if !h.Limiter.Allow(client) {
		h.logger().Warn("runner enrollment rate limited", "client", client)
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}
	var in EnrollRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	res, err := h.Service.Enroll(r.Context(), app.EnrollRequest{Token: in.Token, PublicKey: in.PublicKey,
		Hostname: in.Hostname, OS: in.OS, Arch: in.Arch, Version: in.Version})
	if err != nil {
		h.fail(w, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, status, EnrollResult{RunnerID: res.Runner.ID, Status: string(res.Runner.Status), Fingerprint: res.Runner.Fingerprint})
}
