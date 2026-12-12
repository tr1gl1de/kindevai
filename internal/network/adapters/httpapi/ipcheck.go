package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/network/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// The runners' egress address check (KIN-289), Owner only like everything here: the only place that shows what a
// runner's public address is.

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// RunnerCheckJSON is a runner's egress address check. Mode is undecided, check, skip or legacy (from before the check:
// works as if skipped); state is passed, failed or unknown, code why it failed.
type RunnerCheckJSON struct {
	RunnerID     string            `json:"runnerId"`
	Mode         string            `json:"mode"`
	DecidedAt    *time.Time        `json:"decidedAt"`
	Supported    bool              `json:"supported"`
	Strict       bool              `json:"strict"`
	ExpectedIPv4 string            `json:"expectedIpv4"`
	ExpectedIPv6 string            `json:"expectedIpv6"`
	State        string            `json:"state"`
	Code         string            `json:"code"`
	Routes       []EgressRouteJSON `json:"routes"`
	CheckedAt    *time.Time        `json:"checkedAt"`
}

// EgressRouteJSON is one measured way out of the machine. ConfirmIPv6 is what to confirm for IPv6 (its /64; "" when
// nothing leaves over IPv6).
type EgressRouteJSON struct {
	CLIs        []string `json:"clis"`
	IPv4        string   `json:"ipv4"`
	IPv6        string   `json:"ipv6"`
	IPv6Open    bool     `json:"ipv6Open"`
	ConfirmIPv6 string   `json:"confirmIpv6"`
	Code        string   `json:"code"`
	Verdict     string   `json:"verdict"`
}

// RunnerCheckRequest is the body of PUT /api/network/runner-checks/{id}: mode check (with the addresses to confirm;
// ipv4 "" keeps the current ones), skip or undecided.
type RunnerCheckRequest struct {
	Mode string `json:"mode"`
	IPv4 string `json:"ipv4"`
	IPv6 string `json:"ipv6"`
}

// SkipScope and UnskipScope are the step-up scopes of setting and lifting the skip of a runner.
func SkipScope(runnerID string) string { return "egress_skip:" + runnerID }

// UnskipScope: see SkipScope.
func UnskipScope(runnerID string) string { return "egress_unskip:" + runnerID }

func checkJSON(v app.CheckView) RunnerCheckJSON {
	out := RunnerCheckJSON{RunnerID: v.RunnerID, Mode: string(v.Mode), Supported: v.Supported, Strict: v.Strict,
		ExpectedIPv4: v.ExpectedIPv4, ExpectedIPv6: v.ExpectedIPv6, State: v.State, Code: v.Code,
		Routes: make([]EgressRouteJSON, 0, len(v.Routes)), CheckedAt: v.CheckedAt}
	if !v.DecidedAt.IsZero() {
		out.DecidedAt = &v.DecidedAt
	}
	for _, r := range v.Routes {
		out.Routes = append(out.Routes, EgressRouteJSON{CLIs: r.CLIs, IPv4: r.IPv4, IPv6: r.IPv6, IPv6Open: r.IPv6Open,
			ConfirmIPv6: domain.ConfirmableIPv6(r.IPv6), Code: r.Code, Verdict: r.Verdict})
	}
	return out
}

func (h *Handler) runnerChecks(w http.ResponseWriter, r *http.Request) {
	p, ok := h.owner(w, r)
	if !ok {
		return
	}
	vs, err := h.Service.RunnerChecks(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]RunnerCheckJSON, 0, len(vs))
	for _, v := range vs {
		out = append(out, checkJSON(v))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) setRunnerCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := h.owner(w, r)
	if !ok {
		return
	}
	var in RunnerCheckRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	v, err := h.Service.SetRunnerCheck(r.Context(), p, id, app.CheckRequest(in), false)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, checkJSON(v))
	case !errors.Is(err, domain.ErrStepUpRequired) || h.StepUp == nil:
		h.fail(w, err) // without a step-up service the skip cannot be changed (fail closed)
	default:
		scope := UnskipScope(id)
		if in.Mode == string(domain.CheckSkip) {
			scope = SkipScope(id)
		}
		h.StepUp(func(*http.Request) string { return scope }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			v, err := h.Service.SetRunnerCheck(r.Context(), p, id, app.CheckRequest(in), true)
			if err != nil {
				h.fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, checkJSON(v))
		})).ServeHTTP(w, r)
	}
}

func (h *Handler) requestCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := h.owner(w, r)
	if !ok {
		return
	}
	if err := h.Service.RequestCheck(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
