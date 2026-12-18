package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Agent autonomy in the API (KIN-291): /api/projects/{id}/autonomy (the Owner and project admins read it, only the
// Owner changes it), its pause, and /api/tasks/{id}/autonomy (everyone who sees the task reads it). Whatever loosens
// needs a fresh step-up (KIN-137); the pause and a task's "ask me" take effect at once without one.

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// AutonomyScope and TaskAutonomyScope are the step-up scopes of loosening a project or a task.
func AutonomyScope(projectID string) string { return "autonomy:" + projectID }

// TaskAutonomyScope is the step-up scope of letting a task follow its project again.
func TaskAutonomyScope(taskID string) string { return "autonomy_task:" + taskID }

// AutonomySwitches are the switches of one setting.
type AutonomySwitches struct {
	Start bool `json:"start"`
	Merge bool `json:"merge"`
	// RequireCI: never merge a repository without CI checks (KIN-436); off, one without any is merged like after green CI.
	RequireCI bool `json:"requireCi"`
	ReleasePR bool `json:"releasePr"`
	// BypassPermissions: an implementer's AI CLI runs with its permission prompts off, granted by the runner only
	// inside the verified strict-egress sandbox (KIN-479).
	BypassPermissions bool `json:"bypassPermissions"`
	// AutoDecide: when the agent asks for a decision, take its recommended option instead of waiting (KIN-482; L0/L1
	// choices only).
	AutoDecide bool `json:"autoDecide"`
}

// AutonomySettingView is a setting: preset ask | dev | main | custom; setAt is null when it was never set.
type AutonomySettingView struct {
	AutonomySwitches
	Preset string `json:"preset"`
	// Level is the two-level reading of the switches (KIN-511): review | full | custom (a legacy combination).
	Level string     `json:"level"`
	SetBy string     `json:"setBy"`
	SetAt *time.Time `json:"setAt"`
}

// RepositoryAutonomyView is a repository: own is null when the project's setting applies.
type RepositoryAutonomyView struct {
	Repository string               `json:"repository"`
	Own        *AutonomySettingView `json:"own"`
	InForce    AutonomySettingView  `json:"inForce"`
}

// HoldView is a pause or an "ask me": who and when.
type HoldView struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// ExposureView is a warning to confirm before loosening: code public_repository | unknown_visibility |
// external_tracker.
type ExposureView struct {
	Code         string   `json:"code"`
	Repositories []string `json:"repositories"`
}

// ProjectAutonomyView is GET/PUT /api/projects/{id}/autonomy.
type ProjectAutonomyView struct {
	Project      AutonomySettingView      `json:"project"`
	Repositories []RepositoryAutonomyView `json:"repositories"`
	Pause        *HoldView                `json:"pause"`
	// MemberTasks: tasks started by members follow this setting too, and who allowed it; null: the Owner is asked about
	// the start and the merge of each, whatever its risk (KIN-384).
	MemberTasks *HoldView      `json:"memberTasks"`
	Exposures   []ExposureView `json:"exposures"`
	CanEdit     bool           `json:"canEdit"`
}

// AutonomySwitchesInput are the switches as PUT takes them. MergeWithoutCI is the switch before KIN-436, deprecated:
// a page loaded before the update sends it, and without requireCi it stands for requireCi = !mergeWithoutCi.
type AutonomySwitchesInput struct {
	Start          bool  `json:"start"`
	Merge          bool  `json:"merge"`
	RequireCI      *bool `json:"requireCi"`
	MergeWithoutCI *bool `json:"mergeWithoutCi"` // Deprecated: KIN-436, use requireCi.
	ReleasePR      bool  `json:"releasePr"`
	// BypassPermissions left out is off: a page loaded before KIN-479 switches the bypass off, never on.
	BypassPermissions bool `json:"bypassPermissions"`
	// AutoDecide left out is off, like the bypass (KIN-482).
	AutoDecide bool `json:"autoDecide"`
}

func (s AutonomySwitchesInput) domain() domain.Autonomy {
	a := domain.Autonomy{Start: s.Start, Merge: s.Merge, ReleasePR: s.ReleasePR, Bypass: s.BypassPermissions,
		AutoDecide: s.AutoDecide}
	switch {
	case s.RequireCI != nil:
		a.RequireCI = *s.RequireCI
	case s.MergeWithoutCI != nil:
		a.RequireCI = !*s.MergeWithoutCI
	}
	return a
}

// AutonomyRequest is the body of PUT /api/projects/{id}/autonomy: it replaces the whole setting. A repository
// without own switches follows the project; acknowledged lists the warnings the Owner confirmed.
type AutonomyRequest struct {
	Project      AutonomySwitchesInput            `json:"project"`
	Repositories map[string]AutonomySwitchesInput `json:"repositories"`
	Acknowledged []string                         `json:"acknowledged"`
	MemberTasks  *bool                            `json:"memberTasks"` // left out: unchanged
}

// PauseRequest is the body of PUT /api/projects/{id}/autonomy/pause.
type PauseRequest struct {
	Paused bool `json:"paused"`
}

// AutoActionView is something that ran without asking: action start | merge | merge_without_ci | release_pr (url).
type AutoActionView struct {
	Action       string    `json:"action"`
	PlanRevision int       `json:"planRevision"`
	Repository   string    `json:"repository,omitempty"`
	URL          string    `json:"url,omitempty"`
	At           time.Time `json:"at"`
	EnabledBy    string    `json:"enabledBy"`
	EnabledAt    time.Time `json:"enabledAt"`
}

// TaskAutonomyView is GET/PUT /api/tasks/{id}/autonomy.
type TaskAutonomyView struct {
	InForce AutonomySettingView `json:"inForce"`
	AskMe   *HoldView           `json:"askMe"`
	Pause   *HoldView           `json:"pause"`
	// Member is the member who started the task; memberHeld: the Owner therefore decides its start and its merge.
	Member     *HoldView        `json:"member"`
	MemberHeld bool             `json:"memberHeld"`
	Actions    []AutoActionView `json:"actions"`
	CanEdit    bool             `json:"canEdit"`
}

// AskMeRequest is the body of PUT /api/tasks/{id}/autonomy.
type AskMeRequest struct {
	AskMe bool `json:"askMe"`
}

func settingView(s domain.AutonomySetting) AutonomySettingView {
	v := AutonomySettingView{AutonomySwitches: AutonomySwitches{Start: s.Start, Merge: s.Merge,
		RequireCI: s.RequireCI, ReleasePR: s.ReleasePR, BypassPermissions: s.Bypass, AutoDecide: s.AutoDecide}, Preset: string(s.Preset()), Level: string(s.Level()), SetBy: s.By}
	if !s.At.IsZero() {
		v.SetAt = &s.At
	}
	return v
}

func holdView(h *domain.Hold) *HoldView {
	if h == nil {
		return nil
	}
	return &HoldView{By: h.By, At: h.At}
}

func projectAutonomyView(v app.AutonomyView) ProjectAutonomyView {
	out := ProjectAutonomyView{Project: settingView(v.Project), Repositories: []RepositoryAutonomyView{}, Pause: holdView(v.Pause),
		MemberTasks: holdView(v.MemberPermit), Exposures: []ExposureView{}, CanEdit: v.CanEdit}
	for _, r := range v.Repositories {
		rv := RepositoryAutonomyView{Repository: r.Repository, InForce: settingView(r.InForce)}
		if r.Own != nil {
			own := settingView(*r.Own)
			rv.Own = &own
		}
		out.Repositories = append(out.Repositories, rv)
	}
	for _, e := range v.Exposures {
		out.Exposures = append(out.Exposures, ExposureView{Code: string(e.Code), Repositories: orEmpty(e.Repositories)})
	}
	return out
}

func taskAutonomyView(v app.TaskAutonomyView) TaskAutonomyView {
	out := TaskAutonomyView{InForce: settingView(v.InForce), AskMe: holdView(v.AskMe), Pause: holdView(v.Pause),
		Member: holdView(v.Member), MemberHeld: v.MemberHeld, Actions: []AutoActionView{}, CanEdit: v.CanEdit}
	for _, a := range v.Actions {
		out.Actions = append(out.Actions, AutoActionView{Action: string(a.Action), PlanRevision: a.Revision,
			Repository: a.Repository, URL: a.URL, At: a.At, EnabledBy: a.EnabledBy, EnabledAt: a.EnabledAt})
	}
	return out
}

// confirmed runs next after a fresh step-up for scope; without a step-up service it refuses.
func (h *Handler) confirmed(w http.ResponseWriter, r *http.Request, scope string, next http.HandlerFunc) {
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return scope }, next).ServeHTTP(w, r)
}

func (h *Handler) failAutonomy(w http.ResponseWriter, err error) {
	var ex *app.ExposureError
	if errors.As(err, &ex) {
		httpx.WriteError(w, http.StatusConflict, "warnings_unconfirmed", ex.Error())
		return
	}
	h.fail(w, err)
}

func (h *Handler) autonomy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.ProjectAutonomy(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, projectAutonomyView(v))
}

func (h *Handler) setAutonomy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req AutonomyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	in := app.AutonomyInput{Project: req.Project.domain(), Repositories: map[string]domain.Autonomy{}, MemberTasks: req.MemberTasks}
	for name, s := range req.Repositories {
		in.Repositories[name] = s.domain()
	}
	for _, c := range req.Acknowledged {
		in.Acknowledged = append(in.Acknowledged, domain.Exposure(c))
	}
	if err := h.Service.CheckAutonomy(r.Context(), p, id, in); err != nil { // before the step-up: a refusal keeps the grant
		h.failAutonomy(w, err)
		return
	}
	h.confirmed(w, r, AutonomyScope(id), func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetAutonomy(r.Context(), p, id, in)
		if err != nil {
			h.failAutonomy(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, projectAutonomyView(v))
	})
}

func (h *Handler) setPause(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req PauseRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	set := func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetPause(r.Context(), p, id, req.Paused)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, projectAutonomyView(v))
	}
	if req.Paused || !p.Owner { // the service refuses anyone but the Owner
		set(w, r)
		return
	}
	h.confirmed(w, r, AutonomyScope(id), set)
}

func (h *Handler) taskAutonomy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.TaskAutonomy(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, taskAutonomyView(v))
}

func (h *Handler) setAskMe(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req AskMeRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	set := func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetAskMe(r.Context(), p, id, req.AskMe)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, taskAutonomyView(v))
	}
	if req.AskMe || !p.Owner {
		set(w, r)
		return
	}
	h.confirmed(w, r, TaskAutonomyScope(id), set)
}
