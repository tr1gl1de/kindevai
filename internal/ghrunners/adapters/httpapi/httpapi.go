// Package httpapi exposes the ghrunners context (KIN-214, RFC KIN-A-31 §5): Owner-only management of GitHub
// Actions runners. No handler calls GitHub: repositories come from the last sync, every GitHub call is an outbox job.
package httpapi

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// StepUpFunc guards a dangerous action with a fresh step-up grant of the scope (identity's RequireStepUp).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// Step-up scopes: removing a runner, force-stopping it (a running job is killed) and deploying with the host
// Docker socket (KIN-A-31 §9.2).
func RemoveScope(id string) string    { return "ghrunner_remove:" + id }
func ForceStopScope(id string) string { return "ghrunner_force_stop:" + id }
func BulkScope(op string) string      { return "ghrunners_bulk:" + op }

// HostSocketScope guards a host-socket deploy. Step-up scopes are "<action>:<target>" (identity refuses others, KIN-221).
const HostSocketScope = "ghrunners_host_socket:deploy"

// PublicDindScope guards a confirmed dind deploy for a public repository, PublicDindStartScope a confirmed start of
// such a runner (KIN-223: the privileged sidecar is reachable from workflows of forks' pull requests).
const PublicDindScope = "ghrunners_public_dind:deploy"

func PublicDindStartScope(id string) string { return "ghrunner_public_dind:" + id }

// Handler serves the API.
type Handler struct {
	Service *app.Service
	StepUp  StepUpFunc // nil: dangerous actions are refused
	Logger  *slog.Logger
}

// Register adds the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/github/repositories", h.repositories)
	mux.HandleFunc("POST /api/github/repositories/refresh", h.refresh)
	mux.HandleFunc("GET /api/ghrunners", h.list)
	mux.HandleFunc("POST /api/ghrunners", h.deploy)
	mux.HandleFunc("POST /api/ghrunners/bulk", h.bulk)
	mux.HandleFunc("GET /api/ghrunners/{id}", h.get)
	mux.HandleFunc("PATCH /api/ghrunners/{id}", h.update)
	mux.HandleFunc("DELETE /api/ghrunners/{id}", h.remove)
	mux.HandleFunc("GET /api/ghrunners/{id}/logs", h.logs)
	mux.HandleFunc("POST /api/ghrunners/{id}/logs", h.requestLogs)
	mux.HandleFunc("POST /api/ghrunners/{id}/{op}", h.operate)
	mux.HandleFunc("GET /api/runners/{id}/resource-policy", h.policy)
	mux.HandleFunc("PUT /api/runners/{id}/resource-policy", h.setPolicy)
	mux.HandleFunc("GET /api/runners/{id}/budget", h.budget)
	mux.HandleFunc("GET /api/runners/{id}/governor-decisions", h.decisions)
	mux.HandleFunc("GET /api/runners/{id}/docker-modes", h.dockerModes)
	mux.HandleFunc("PUT /api/runners/{id}/critical-apps", h.setCriticalApps)
	mux.HandleFunc("GET /api/runners/{id}/schedule", h.schedule)
	mux.HandleFunc("PUT /api/runners/{id}/schedule", h.setSchedule)
	mux.HandleFunc("PUT /api/ghrunners/{id}/schedule", h.setRunnerSchedule)
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

// fail maps domain errors onto statuses and stable codes.
func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	conflict := func(code, msg string) { httpx.WriteError(w, http.StatusConflict, code, msg) }
	switch {
	case errors.Is(err, protocol.ErrAgentUpdateRequired): // KIN-231
		httpx.WriteError(w, http.StatusConflict, "agent_update_required",
			"the runner's agent does not support this yet; update the agent on the server first")
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "runner or node not found")
	case errors.Is(err, domain.ErrOversubscribed):
		conflict("oversubscribed", "the runners' limits exceed the node's CI capacity; confirm to oversubscribe")
	case errors.Is(err, domain.ErrOperationInProgress):
		conflict("operation_in_progress", "another operation on this runner is in progress")
	case errors.Is(err, domain.ErrWorkloadsUnsupported):
		conflict("workloads_unsupported", "the node does not run CI workloads in this Docker mode (ai-runner --ci-workloads)")
	case errors.Is(err, domain.ErrNodeFull):
		conflict("node_full", "a node runs at most 16 runners")
	case errors.Is(err, domain.ErrNodeUnavailable):
		conflict("node_unavailable", "the node is not approved")
	case errors.Is(err, domain.ErrRepoUnavailable):
		conflict("repo_unavailable", "the repository is not available to the GitHub App")
	case errors.Is(err, domain.ErrInstallationSuspended):
		conflict("installation_suspended", "the repository's account has suspended the GitHub App; an owner of the "+
			"account has to unsuspend it on GitHub")
	case errors.Is(err, domain.ErrInstallationRefused):
		conflict(refusedCode(err), "GitHub refuses the App access to the repository's account")
	case errors.Is(err, domain.ErrInvalidState):
		conflict("invalid_state", "not possible in the runner's state")
	case errors.Is(err, domain.ErrNodeOffline):
		conflict("node_offline", "the node is not connected")
	case errors.Is(err, domain.ErrCriticalApps):
		conflict("critical_apps", "the node hosts other applications: host-socket gives jobs root on the node and no "+
			"resource limit; confirm to deploy anyway")
	case errors.Is(err, domain.ErrPublicRepository):
		conflict("public_repository", "host-socket is never allowed for a public repository")
	case errors.Is(err, domain.ErrPublicRepositoryDind):
		conflict("public_repository_dind", "the repository is public: a workflow from a fork's pull request can take "+
			"root on the node through the privileged dind sidecar; confirm (confirmPublicDind) or use isolated mode")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("ghrunners API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// RepositoryView is a repository the App can reach.
type RepositoryView struct {
	ID       int64     `json:"id"`
	FullName string    `json:"fullName"`
	Private  bool      `json:"private"`
	Archived bool      `json:"archived"`
	SyncedAt time.Time `json:"syncedAt"`
	// Blocked: its installation is suspended or refused ("suspended" or domain.Refusal…), so it takes no runner.
	Blocked string `json:"blocked,omitempty"`
}

// InstallationView is an account that gives the App nothing, and why (KIN-621).
type InstallationView struct {
	Account string `json:"account"`
	Reason  string `json:"reason"`
}

func (h *Handler) repositories(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rs, err := h.Service.Repositories(r.Context(), p, r.URL.Query().Get("query"))
	if err != nil {
		h.fail(w, err)
		return
	}
	suspended := h.Service.Suspensions(r.Context())
	out := make([]RepositoryView, 0, len(rs))
	for _, x := range rs {
		v := RepositoryView{ID: x.ID, FullName: x.FullName, Private: x.Private, Archived: x.Archived, SyncedAt: x.SyncedAt}
		if i, ok := suspended.Find(x); ok {
			v.Blocked = i.Reason()
		}
		out = append(out, v)
	}
	installations := make([]InstallationView, 0, len(suspended))
	for _, i := range suspended {
		installations = append(installations, InstallationView{Account: i.Account, Reason: i.Reason()})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"repositories": out, "installations": installations})
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.RefreshRepositories(r.Context(), p); err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// ResourcesView are a runner's limits.
type ResourcesView struct {
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
	SwapBytes   int64 `json:"swapBytes"`
	CPUWeight   int   `json:"cpuWeight"`
}

// OperationView is the operation in flight.
type OperationView struct {
	ID    string    `json:"id"`
	Op    string    `json:"op"`
	Since time.Time `json:"since"`
}

// RunnerView is a runner as the Owner sees it.
type RunnerView struct {
	ID             string `json:"id"`
	NodeID         string `json:"nodeId"`
	Name           string `json:"name"`
	RepositoryID   int64  `json:"repositoryId"`
	Repository     string `json:"repository"`
	RepositoryGone bool   `json:"repositoryGone"`
	// InstallationSuspended: the repository's account has suspended the GitHub App (KIN-619); until it lifts that,
	// Kindevai cannot manage the runner on GitHub.
	InstallationSuspended bool `json:"installationSuspended"`
	// InstallationRefusal: why GitHub refuses the App that installation for another reason (KIN-621, domain.Refusal…).
	InstallationRefusal string   `json:"installationRefusal,omitempty"`
	Labels              []string `json:"labels"`
	Image               string   `json:"image"`
	DockerMode          string   `json:"dockerMode"`
	// TrustedHostSocket: the Owner's trusted opt-in (host-socket). ResourceGuarantee is false then: containers the
	// job starts through the host socket are outside the runner's limits (the UI warns, KIN-217).
	TrustedHostSocket bool            `json:"trustedHostSocket"`
	ResourceGuarantee bool            `json:"resourceGuarantee"`
	Resources         ResourcesView   `json:"resources"`
	Priority          int             `json:"priority"`
	DrainTimeoutSec   int64           `json:"drainTimeoutSec"`
	Desired           string          `json:"desired"`
	ManualOff         bool            `json:"manualOff"`
	Registration      string          `json:"registration"`
	GitHubRunnerID    int64           `json:"githubRunnerId,omitempty"`
	Actual            string          `json:"actual"`
	Reason            string          `json:"reason,omitempty"`
	ReasonDetail      string          `json:"reasonDetail,omitempty"`
	ReportedAt        *time.Time      `json:"reportedAt"`
	Usage             json.RawMessage `json:"usage,omitempty"`
	Operation         *OperationView  `json:"operation"`
	// Schedule overrides the node's schedule (null: the node's, KIN-216).
	Schedule  *protocol.Schedule `json:"schedule"`
	CreatedAt time.Time          `json:"createdAt"`
	UpdatedAt time.Time          `json:"updatedAt"`
}

func view(x domain.Runner, now time.Time) RunnerView {
	v := RunnerView{ID: x.ID, NodeID: x.NodeID, Name: x.Name, RepositoryID: x.Repo.ID, Repository: x.Repo.FullName,
		RepositoryGone: x.Repo.Gone, Labels: x.Spec.Labels, Image: x.Spec.Image, DockerMode: app.Wire(x).EffectiveDockerMode(),
		TrustedHostSocket: x.Spec.TrustedHostSocket, ResourceGuarantee: app.Wire(x).EffectiveDockerMode() != protocol.DockerModeHostSocket,
		Resources: ResourcesView(x.Spec.Resources), Priority: x.Spec.Priority, DrainTimeoutSec: cmp.Or(x.Spec.DrainTimeoutSec, int64(protocol.DefaultDrainTimeoutSec)),
		Desired: x.Desired, ManualOff: x.ManualOff, Registration: x.Registration, GitHubRunnerID: x.GitHubRunnerID,
		Actual: x.Status.Actual, Reason: x.Status.Reason, ReasonDetail: x.Status.ReasonDetail, ReportedAt: x.Status.ReportedAt,
		CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
	if x.Status.UsageJSON != "" {
		v.Usage = json.RawMessage(x.Status.UsageJSON)
	}
	v.Schedule, _ = app.RunnerSchedule(x) // validated when stored
	if x.Locked(now) {
		v.Operation = &OperationView{ID: x.Op.ID, Op: x.Op.Kind, Since: x.Op.At}
	}
	if v.Labels == nil {
		v.Labels = []string{}
	}
	return v
}

func (h *Handler) view(ctx context.Context, x domain.Runner) RunnerView {
	v := view(x, h.Service.Now())
	blocked(&v, x, h.Service.Suspensions(ctx))
	return v
}

// blocked marks the runner of a suspended or refused installation.
func blocked(v *RunnerView, x domain.Runner, installations domain.Suspensions) {
	if i, ok := installations.Find(x.Repo); ok && !x.Repo.Gone {
		v.InstallationSuspended, v.InstallationRefusal = i.Refusal == "", i.Refusal
	}
}

// refusedCode is the 409 code of an ErrInstallationRefused: one per reason, so the UI can say which.
func refusedCode(err error) string {
	var r *domain.RefusedError
	if errors.As(err, &r) {
		return "installation_" + r.Refusal
	}
	return "installation_" + domain.RefusalForbidden
}

func (h *Handler) views(ctx context.Context, rs []domain.Runner) []RunnerView {
	now, suspended := h.Service.Now(), h.Service.Suspensions(ctx)
	out := make([]RunnerView, 0, len(rs))
	for _, x := range rs {
		v := view(x, now)
		blocked(&v, x, suspended)
		out = append(out, v)
	}
	return out
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rs, err := h.Service.List(r.Context(), p, r.URL.Query().Get("node"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"runners": h.views(r.Context(), rs)})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	x, err := h.Service.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, h.view(r.Context(), x))
}

// DeployRequest deploys Count runners of one repository on each node; zero spec fields take the defaults.
type DeployRequest struct {
	NodeIDs                 []string `json:"nodeIds"`
	Count                   int      `json:"count"`
	RepositoryID            int64    `json:"repositoryId"`
	Labels                  []string `json:"labels"`
	Image                   string   `json:"image"`
	DockerMode              string   `json:"dockerMode"`
	TrustedHostSocket       bool     `json:"trustedHostSocket"`
	CPUMillis               int64    `json:"cpuMillis"`
	MemoryBytes             int64    `json:"memoryBytes"`
	SwapBytes               int64    `json:"swapBytes"`
	CPUWeight               int      `json:"cpuWeight"`
	Priority                *int     `json:"priority"`
	DrainTimeoutSec         *int64   `json:"drainTimeoutSec"`
	ConfirmOversubscription bool     `json:"confirmOversubscription"`
	// ConfirmCriticalApps: host-socket on a node hosting other applications (409 critical_apps otherwise).
	ConfirmCriticalApps bool `json:"confirmCriticalApps"`
	// ConfirmPublicDind: dind for a public repository (409 public_repository_dind otherwise; needs a step-up).
	ConfirmPublicDind bool `json:"confirmPublicDind"`
}

func (h *Handler) deploy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req DeployRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	run := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs, err := h.Service.Deploy(r.Context(), p, app.DeployInput{NodeIDs: req.NodeIDs, Count: req.Count,
			RepositoryID: req.RepositoryID, ConfirmOversubscription: req.ConfirmOversubscription,
			ConfirmCriticalApps: req.ConfirmCriticalApps, ConfirmPublicDind: req.ConfirmPublicDind,
			Spec: app.SpecInput{Labels: req.Labels, Image: req.Image, DockerMode: req.DockerMode,
				TrustedHostSocket: req.TrustedHostSocket, CPUMillis: req.CPUMillis, MemoryBytes: req.MemoryBytes,
				SwapBytes: req.SwapBytes, CPUWeight: req.CPUWeight, Priority: req.Priority, DrainTimeoutSec: req.DrainTimeoutSec}})
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, map[string]any{"runners": h.views(r.Context(), rs)})
	})
	if req.DockerMode == protocol.DockerModeHostSocket {
		h.guard(func(*http.Request) string { return HostSocketScope }, run).ServeHTTP(w, r)
		return
	}
	if req.ConfirmPublicDind {
		h.guard(func(*http.Request) string { return PublicDindScope }, run).ServeHTTP(w, r)
		return
	}
	run.ServeHTTP(w, r)
}

// guard wraps next with the step-up (none configured: refused).
func (h *Handler) guard(scope func(*http.Request) string, next http.Handler) http.Handler {
	if h.StepUp == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpx.WriteError(w, http.StatusForbidden, "step_up_unavailable", "this action needs a step-up confirmation")
		})
	}
	return h.StepUp(scope, next)
}

// UpdateRequest changes a runner's spec; absent fields keep their value.
type UpdateRequest struct {
	Labels                  *[]string `json:"labels"`
	Image                   *string   `json:"image"`
	CPUMillis               *int64    `json:"cpuMillis"`
	MemoryBytes             *int64    `json:"memoryBytes"`
	SwapBytes               *int64    `json:"swapBytes"`
	CPUWeight               *int      `json:"cpuWeight"`
	Priority                *int      `json:"priority"`
	DrainTimeoutSec         *int64    `json:"drainTimeoutSec"`
	ConfirmOversubscription bool      `json:"confirmOversubscription"`
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req UpdateRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	x, err := h.Service.Update(r.Context(), p, r.PathValue("id"), app.UpdateInput(req))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, h.view(r.Context(), x))
}

func (h *Handler) runOp(w http.ResponseWriter, r *http.Request, p auth.Principal, id, op string) {
	h.runOpConfirmed(w, r, p, id, op, false)
}

func (h *Handler) runOpConfirmed(w http.ResponseWriter, r *http.Request, p auth.Principal, id, op string, confirmPublicDind bool) {
	x, err := h.Service.OperateConfirmed(r.Context(), p, id, op, confirmPublicDind)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, h.view(r.Context(), x))
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !p.Owner { // refused before the step-up, so a refusal does not use up a grant
		h.fail(w, domain.ErrForbidden)
		return
	}
	h.guard(func(*http.Request) string { return RemoveScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.runOp(w, r, p, id, domain.OpRemove)
	})).ServeHTTP(w, r)
}

func (h *Handler) operate(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	op, known := app.HTTPOps[r.PathValue("op")]
	if !known || op == domain.OpRemove {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "unknown operation")
		return
	}
	if op == domain.OpStart {
		h.start(w, r, p, id)
		return
	}
	if op != domain.OpForceStop {
		h.runOp(w, r, p, id, op)
		return
	}
	if !p.Owner {
		h.fail(w, domain.ErrForbidden)
		return
	}
	h.guard(func(*http.Request) string { return ForceStopScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.runOp(w, r, p, id, op)
	})).ServeHTTP(w, r)
}

// StartRequest is the optional body of a start: confirmPublicDind starts a dind runner of a public repository
// (409 public_repository_dind otherwise; needs a step-up).
type StartRequest struct {
	ConfirmPublicDind bool `json:"confirmPublicDind"`
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request, p auth.Principal, id string) {
	var req StartRequest
	// The body is optional: none (also a chunked empty one) is a plain start.
	body := bufio.NewReader(r.Body)
	if _, err := body.Peek(1); err == nil {
		r.Body = struct {
			io.Reader
			io.Closer
		}{body, r.Body}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
	}
	if !req.ConfirmPublicDind {
		h.runOp(w, r, p, id, domain.OpStart)
		return
	}
	if !p.Owner { // refused before the step-up, so a refusal does not use up a grant
		h.fail(w, domain.ErrForbidden)
		return
	}
	h.guard(func(*http.Request) string { return PublicDindStartScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.runOpConfirmed(w, r, p, id, domain.OpStart, true)
	})).ServeHTTP(w, r)
}

// BulkRequest runs one operation (API spelling: start, stop, drain, force-stop, restart, update, reregister,
// remove) on several runners.
type BulkRequest struct {
	IDs []string `json:"ids"`
	Op  string   `json:"op"`
}

// BulkItem is one runner's outcome ("" Error: queued).
type BulkItem struct {
	ID    string `json:"id"`
	Error string `json:"error,omitempty"`
}

func bulkCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, protocol.ErrAgentUpdateRequired): // KIN-231
		return "agent_update_required"
	case errors.Is(err, domain.ErrOperationInProgress):
		return "operation_in_progress"
	case errors.Is(err, domain.ErrInvalidState):
		return "invalid_state"
	case errors.Is(err, domain.ErrPublicRepositoryDind): // a bulk start never confirms (KIN-223)
		return "public_repository_dind"
	case errors.Is(err, domain.ErrPublicRepository):
		return "public_repository"
	case errors.Is(err, domain.ErrRepoUnavailable):
		return "repo_unavailable"
	case errors.Is(err, domain.ErrInstallationSuspended):
		return "installation_suspended"
	case errors.Is(err, domain.ErrInstallationRefused):
		return refusedCode(err)
	}
	return "failed"
}

func (h *Handler) bulk(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req BulkRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	op, known := app.HTTPOps[req.Op]
	if !known {
		h.fail(w, &domain.ValidationError{Field: "op", Code: "unknown"})
		return
	}
	run := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := h.Service.Bulk(r.Context(), p, req.IDs, op)
		if err != nil {
			h.fail(w, err)
			return
		}
		out := make([]BulkItem, 0, len(res))
		for _, x := range res {
			if x.Error != nil && bulkCode(x.Error) == "failed" {
				h.logger().Error("ghrunners bulk", "runner", x.ID, "err", x.Error)
			}
			out = append(out, BulkItem{ID: x.ID, Error: bulkCode(x.Error)})
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"results": out})
	})
	if op == domain.OpRemove || op == domain.OpForceStop {
		if !p.Owner {
			h.fail(w, domain.ErrForbidden)
			return
		}
		h.guard(func(*http.Request) string { return BulkScope(op) }, run).ServeHTTP(w, r)
		return
	}
	run.ServeHTTP(w, r)
}

// LogsView is the runner's latest container log tail.
type LogsView struct {
	ActionID  string     `json:"actionId,omitempty"`
	Pending   bool       `json:"pending"`
	Data      string     `json:"data"`
	Truncated bool       `json:"truncated"`
	At        *time.Time `json:"at"`
}

func logsView(v app.LogsView) LogsView {
	out := LogsView{ActionID: v.ActionID, Pending: v.Pending, Data: v.Data, Truncated: v.Truncated}
	if !v.At.IsZero() {
		at := v.At
		out.At = &at
	}
	return out
}

func (h *Handler) logs(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Logs(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, logsView(v))
}

func (h *Handler) requestLogs(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	tail := 0
	if s := r.URL.Query().Get("tailLines"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			h.fail(w, &domain.ValidationError{Field: "tailLines", Code: "invalid"})
			return
		}
		tail = n
	}
	v, err := h.Service.RequestLogs(r.Context(), p, r.PathValue("id"), tail)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, logsView(v))
}

// BudgetJSON is a node's CI budget (0: no limit on that resource).
type BudgetJSON struct {
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
}

// PolicyView is a node's resource policy and CI budget.
type PolicyView struct {
	Policy    protocol.ResourcePolicy `json:"policy"`
	Default   bool                    `json:"default"`
	Budget    BudgetJSON              `json:"budget"`
	UpdatedAt *time.Time              `json:"updatedAt"`
}

func policyView(v app.PolicyView) PolicyView {
	return PolicyView{Policy: v.Policy, Default: v.Default, Budget: BudgetJSON(v.Budget), UpdatedAt: v.UpdatedAt}
}

func (h *Handler) policy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Policy(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, policyView(v))
}

// PolicyRequest replaces a node's resource policy and CI budget.
type PolicyRequest struct {
	Policy protocol.ResourcePolicy `json:"policy"`
	Budget BudgetJSON              `json:"budget"`
}

func (h *Handler) setPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PolicyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	set := func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetPolicy(r.Context(), p, id, req.Policy, app.Budget(req.Budget))
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, policyView(v))
	}
	weakens, err := h.Service.CheckPolicy(r.Context(), p, id, req.Policy, app.Budget(req.Budget)) // KIN-452
	switch {
	case err != nil:
		h.fail(w, err)
	case !weakens: // tightening or capacity only
		set(w, r)
	default:
		h.guard(func(*http.Request) string { return PolicyScope(id) }, http.HandlerFunc(set)).ServeHTTP(w, r)
	}
}

// PolicyScope is the step-up scope of a resource policy that weakens node id's protection (KIN-452).
func PolicyScope(id string) string { return "ghrunners_policy:" + stepupscope.Target(id) }

// BudgetView is a node's CI capacity, what its runners are given and what is left (negative: oversubscribed).
type BudgetView struct {
	Source    string     `json:"source"` // budget | hardware | unknown
	Capacity  BudgetJSON `json:"capacity"`
	Allocated BudgetJSON `json:"allocated"`
	Available BudgetJSON `json:"available"`
	Runners   int        `json:"runners"`
}

func (h *Handler) budget(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Budget(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	c, a := v.Capacity, v.Allocated
	httpx.WriteJSON(w, http.StatusOK, BudgetView{Source: c.Source, Runners: v.Runners,
		Capacity:  BudgetJSON{CPUMillis: c.CPUMillis, MemoryBytes: c.MemoryBytes},
		Allocated: BudgetJSON{CPUMillis: a.CPUMillis, MemoryBytes: a.MemoryBytes},
		Available: BudgetJSON{CPUMillis: c.CPUMillis - a.CPUMillis, MemoryBytes: c.MemoryBytes - a.MemoryBytes}})
}

// DecisionView is one governor decision.
type DecisionView struct {
	ID         string    `json:"id"`
	RunnerID   string    `json:"runnerId,omitempty"`
	At         time.Time `json:"at"`
	Action     string    `json:"action"`
	Reason     string    `json:"reason"`
	Detail     string    `json:"detail,omitempty"`
	ReceivedAt time.Time `json:"receivedAt"`
}

func (h *Handler) decisions(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	ds, err := h.Service.Decisions(r.Context(), p, r.PathValue("id"), limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]DecisionView, 0, len(ds))
	for _, d := range ds {
		out = append(out, DecisionView{ID: d.ID, RunnerID: d.RunnerID, At: d.At, Action: d.Action, Reason: d.Reason,
			Detail: d.Detail, ReceivedAt: d.ReceivedAt})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"decisions": out})
}

// ModeProfileView is one Docker mode's risk profile on a node (KIN-217).
type ModeProfileView struct {
	Mode              string `json:"mode"`
	Available         bool   `json:"available"`
	Recommended       bool   `json:"recommended"`
	ResourceGuarantee bool   `json:"resourceGuarantee"`
	SecurityBoundary  bool   `json:"securityBoundary"`
	Trusted           bool   `json:"trusted"`
	NeedsConfirmation bool   `json:"needsConfirmation"`
	Risk              string `json:"risk"`
}

// DockerModesView is GET /api/runners/{id}/docker-modes.
type DockerModesView struct {
	NodeID            string            `json:"nodeId"`
	CriticalApps      bool              `json:"criticalApps"`
	CriticalAppsBy    string            `json:"criticalAppsBy,omitempty"`
	CriticalAppsAt    *time.Time        `json:"criticalAppsAt,omitempty"`
	ForeignContainers *int              `json:"foreignContainers"` // null: unknown (counts as protected)
	ForeignAt         *time.Time        `json:"foreignAt,omitempty"`
	Protected         bool              `json:"protected"`
	Modes             []ModeProfileView `json:"modes"`
}

func (h *Handler) writeModes(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	v, err := h.Service.DockerModes(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := DockerModesView{NodeID: v.NodeID, CriticalApps: v.CriticalApps, CriticalAppsBy: v.CriticalAppsBy,
		CriticalAppsAt: v.CriticalAppsAt, ForeignContainers: v.ForeignContainers, ForeignAt: v.ForeignAt, Protected: v.Protected,
		Modes: make([]ModeProfileView, 0, len(v.Modes))}
	for _, m := range v.Modes {
		out.Modes = append(out.Modes, ModeProfileView(m))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) dockerModes(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	h.writeModes(w, r, p)
}

// CriticalAppsRequest sets the Owner's flag that a node hosts critical third-party applications.
type CriticalAppsRequest struct {
	CriticalApps bool `json:"criticalApps"`
}

func (h *Handler) setCriticalApps(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req CriticalAppsRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	set := func(w http.ResponseWriter, r *http.Request) {
		if err := h.Service.SetCriticalApps(r.Context(), p, id, req.CriticalApps); err != nil {
			h.fail(w, err)
			return
		}
		h.writeModes(w, r, p)
	}
	if req.CriticalApps { // marking protects the machine: never asks
		set(w, r)
		return
	}
	marked, err := h.Service.CheckCriticalApps(r.Context(), p, id) // KIN-452: refusals before the step-up
	if err != nil {
		h.fail(w, err)
		return
	}
	if !marked { // nothing to clear
		set(w, r)
		return
	}
	h.guard(func(*http.Request) string { return CriticalAppsScope(id) }, http.HandlerFunc(set)).ServeHTTP(w, r)
}

// CriticalAppsScope is the step-up scope of clearing the "critical applications" mark of node id (KIN-452): without
// the mark host-socket runners may be deployed next to the machine's other applications.
func CriticalAppsScope(id string) string { return "ghrunners_critical_apps:" + stepupscope.Target(id) }

// ScheduleView is a node's schedule (null: always on) and its policy after a host boot (KIN-216).
type ScheduleView struct {
	Schedule *protocol.Schedule `json:"schedule"`
	OnBoot   string             `json:"onBoot"`
}

func (h *Handler) schedule(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Schedule(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ScheduleView{Schedule: v.Schedule, OnBoot: v.OnBoot})
}

// ScheduleRequest replaces a node's schedule (null: always on) and on_boot ("" = respect_policy), or a runner's
// schedule override (null: the node's; onBoot is not used there).
type ScheduleRequest struct {
	Schedule *protocol.Schedule `json:"schedule"`
	OnBoot   string             `json:"onBoot"`
}

func (h *Handler) setSchedule(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ScheduleRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	v, err := h.Service.SetSchedule(r.Context(), p, r.PathValue("id"), req.Schedule, req.OnBoot)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ScheduleView{Schedule: v.Schedule, OnBoot: v.OnBoot})
}

func (h *Handler) setRunnerSchedule(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ScheduleRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	x, err := h.Service.SetRunnerSchedule(r.Context(), p, r.PathValue("id"), req.Schedule)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, h.view(r.Context(), x))
}
