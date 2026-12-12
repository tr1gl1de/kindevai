package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Installing an AI CLI on a runner (KIN-290, KB KIN-A-18): POST /api/runners/{id}/clis/{cli}/install, without a body: cli is
// claude or codex, everything else is the runner's. Owner only, with a fresh step-up (KIN-137) for "cli_install:<runner
// id>"; audited. 202; progress and outcome show as cliInstall of the runner.

// CLIInstallScope is the step-up scope of installing a CLI on one runner.
func CLIInstallScope(runnerID string) string { return "cli_install:" + runnerID }

// CLIInstallView is a runner's latest CLI install. Phase: queued, preparing, downloading (percent), unpacking, checking,
// installed or failed (code).
type CLIInstallView struct {
	RequestID   string     `json:"requestId"`
	CLI         string     `json:"cli"`
	Phase       string     `json:"phase"`
	Percent     int        `json:"percent"`
	Version     string     `json:"version"`
	Code        string     `json:"code"`
	RequestedAt time.Time  `json:"requestedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

func cliInstallView(v app.CLIInstallView) CLIInstallView {
	return CLIInstallView{RequestID: v.RequestID, CLI: v.CLI, Phase: v.Phase, Percent: v.Percent, Version: v.Version, Code: v.Code,
		RequestedAt: v.RequestedAt, FinishedAt: v.FinishedAt}
}

// cliInstalls loads the runners' latest installs (runnerID "": all); a failure leaves them out, the use case still
// refuses a second one.
func (h *Handler) cliInstalls(ctx context.Context, runnerID string) map[string]app.CLIInstallView {
	if h.CLIInstalls == nil {
		return nil
	}
	m, err := h.CLIInstalls.Latest(ctx, runnerID)
	if err != nil {
		h.logger().Error("loading CLI installs", "err", err)
		return nil
	}
	return m
}

func withCLIInstall(v RunnerView, m map[string]app.CLIInstallView) RunnerView {
	if i, ok := m[v.ID]; ok {
		iv := cliInstallView(i)
		v.CLIInstall = &iv
	}
	return v
}

func (h *Handler) installCLI(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, cli := r.PathValue("id"), r.PathValue("cli")
	if err := h.CLIInstalls.Check(r.Context(), p, id, cli); err != nil { // before the step-up: a refusal keeps the grant
		h.failCLIInstall(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return CLIInstallScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i, err := h.CLIInstalls.Request(r.Context(), p, id, cli)
		if err != nil {
			h.failCLIInstall(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusAccepted, cliInstallView(app.CLIInstallView{CLIInstall: i, Phase: app.InstallQueued}))
	})).ServeHTTP(w, r)
}

func (h *Handler) failCLIInstall(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrUnknownCLI):
		httpx.WriteError(w, http.StatusNotFound, "unknown_cli", "only claude and codex can be installed")
	case errors.Is(err, domain.ErrCLIInstalled):
		httpx.WriteError(w, http.StatusConflict, "cli_installed",
			"this CLI is installed on the runner already; an installation the panel did not make is never changed")
	case errors.Is(err, domain.ErrCLIInstallRunning):
		httpx.WriteError(w, http.StatusConflict, "cli_install_running", "a CLI install of this runner is still running")
	case errors.Is(err, domain.ErrRunnerOffline):
		httpx.WriteError(w, http.StatusConflict, "runner_offline", "the runner must be online to install a CLI")
	case errors.Is(err, protocol.ErrAgentUpdateRequired):
		httpx.WriteError(w, http.StatusConflict, "cli_install_unavailable",
			"this runner does not install CLIs from the panel (its agent is older, or runs with --cli-install=off); install it on the server")
	default:
		h.fail(w, err)
	}
}
