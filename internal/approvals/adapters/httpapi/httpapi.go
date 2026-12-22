// Package httpapi exposes the Approval Center (/api/approvals), the project risk policy
// (/api/projects/{id}/risk-policy) and a task's plan revisions with their diff (/api/tasks/{id}/revisions/{n}).
// Only the Owner approves or rejects; Project Admins see their projects' approvals and policy; everyone who sees a
// task sees its revisions.
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// Handler serves the approvals API.
type Handler struct {
	Service *app.Service
	StepUp  StepUpFunc // KIN-291: confirms whatever loosens the agents' autonomy; nil refuses it
	Logger  *slog.Logger
}

// FindingView is a policy rule that matched a path.
type FindingView struct {
	Category   string `json:"category"`
	Risk       string `json:"risk"`
	Pattern    string `json:"pattern"`
	Repository string `json:"repository"`
	Path       string `json:"path"`
}

// ApprovalView is an approval in the list and the details.
type ApprovalView struct {
	ID          string `json:"id"`
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName,omitempty"`
	// StartedByMember is the login of the member who started the task (KIN-384): the Owner is asked whatever its risk.
	StartedByMember string        `json:"startedByMember,omitempty"`
	TaskID          string        `json:"taskId"`
	TaskTitle       string        `json:"taskTitle"`
	PlanRevision    int           `json:"planRevision"`
	PlanHash        string        `json:"planHash"`
	Scope           string        `json:"scope"`
	Reason          string        `json:"reason"`
	StepKey         string        `json:"stepKey,omitempty"`
	Paths           []string      `json:"paths"`
	Risk            string        `json:"risk"`
	ProposedRisk    string        `json:"proposedRisk,omitempty"`
	Findings        []FindingView `json:"findings"`
	State           string        `json:"state"`
	Approver        string        `json:"approver,omitempty"`
	Comment         string        `json:"comment,omitempty"`
	RequestedAt     time.Time     `json:"requestedAt"`
	DecidedAt       *time.Time    `json:"decidedAt"`
	// Resolution is what a conflict resolution's approval shows (reason conflict_resolved, KIN-389): plain words, no code.
	Resolution *ResolutionView `json:"resolution,omitempty"`
}

// ResolutionView is a conflict resolution in plain words (KIN-389); Summary is the agent's own account (untrusted text).
type ResolutionView struct {
	Repository string `json:"repository"`
	Round      int    `json:"round"`
	Summary    string `json:"summary"`
	Tests      string `json:"tests"`
	Reviewed   bool   `json:"reviewed"`
	Beyond     bool   `json:"beyond"`
}

// StepView is one plan step.
type StepView struct {
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Repository   string   `json:"repository"`
	Role         string   `json:"role,omitempty"`
	Scope        []string `json:"scope"`
	DependsOn    []string `json:"dependsOn"`
	Capabilities []string `json:"capabilities"`
	Reads        []string `json:"reads"` // other repositories the step looks at (KIN-329)
}

// PlanView is a plan as the planner proposed it.
type PlanView struct {
	Summary     string     `json:"summary"`
	Risk        string     `json:"risk"`
	MaxParallel int        `json:"maxParallel"`
	Steps       []StepView `json:"steps"`
	Tests       []string   `json:"tests"`
	Contracts   []string   `json:"contracts"`
	Migrations  []string   `json:"migrations"`
	Docs        []string   `json:"docs"`
	// Repositories the steps change, with the planner's reason (KIN-325).
	Repositories []PlanRepositoryView `json:"repositories"`
}

// PlanRepositoryView is a repository the plan changes.
type PlanRepositoryView struct {
	Repository string `json:"repository"`
	Why        string `json:"why,omitempty"`
}

// RevisionView is a plan revision.
type RevisionView struct {
	Number    int       `json:"number"`
	Hash      string    `json:"hash"`
	Risk      string    `json:"risk"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	Plan      PlanView  `json:"plan"`
}

// TaskView is the task an approval belongs to.
type TaskView struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	State        string `json:"state"`
	PlanRevision int    `json:"planRevision"`
}

// ChangeView is one difference from the previous revision; a list field also lists the items added and removed.
type ChangeView struct {
	Kind    string   `json:"kind"`
	StepKey string   `json:"stepKey,omitempty"`
	Field   string   `json:"field"`
	Before  string   `json:"before"`
	After   string   `json:"after"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// RevisionDiffView is GET /api/tasks/{id}/revisions/{n}: the revision, the one it is compared with (null for
// revision 1) and what changed.
type RevisionDiffView struct {
	Task     TaskView      `json:"task"`
	Revision RevisionView  `json:"revision"`
	Previous *RevisionView `json:"previous"`
	Changes  []ChangeView  `json:"changes"`
}

// DetailView is GET /api/approvals/{id}.
type DetailView struct {
	Approval  ApprovalView   `json:"approval"`
	Task      TaskView       `json:"task"`
	Revision  RevisionView   `json:"revision"`
	Previous  *RevisionView  `json:"previous"`
	Changes   []ChangeView   `json:"changes"`
	Related   []ApprovalView `json:"related"`
	CanDecide bool           `json:"canDecide"`
	// Fingerprint of the changes of a pending merge request: send it as `reviewed` with the approve (KIN-516).
	Fingerprint string `json:"fingerprint,omitempty"`
}

// DecisionRequest is the body of approve and reject: the revision and hash the Owner reviewed.
type DecisionRequest struct {
	PlanRevision int    `json:"planRevision"`
	PlanHash     string `json:"planHash"`
	Comment      string `json:"comment"`
	Reviewed     string `json:"reviewed,omitempty"` // KIN-516: the changes fingerprint the Owner saw
}

// RuleView is one category rule of a risk policy.
type RuleView struct {
	Category string   `json:"category"`
	Risk     string   `json:"risk"`
	Patterns []string `json:"patterns"`
	// Suspect names the patterns that do not work as written (KIN-593); a PUT ignores it.
	Suspect []SuspectView `json:"suspect,omitempty"`
}

// SuspectView is a stored pattern that does not work as written; Code is the one a changed list is refused with.
type SuspectView struct {
	Pattern string `json:"pattern"`
	Code    string `json:"code"`
}

// PolicyView is GET/PUT /api/projects/{id}/risk-policy. Defaults are the recommended rules (domain.DefaultPolicy), which
// the panel offers per category, MaxPatterns how many paths one may have (KIN-593).
type PolicyView struct {
	Custom   bool       `json:"custom"`
	Rules    []RuleView `json:"rules"`
	Defaults []RuleView `json:"defaults"`
	// Version names these rules; a PUT sends it back and gets 409 policy_changed once they are no longer in force.
	Version     string `json:"version"`
	MaxPatterns int    `json:"maxPatterns"`
	// DefaultsVersion names Defaults; a reset sends it back.
	DefaultsVersion string `json:"defaultsVersion"`
}

// PolicyRequest is the body of PUT /api/projects/{id}/risk-policy.
type PolicyRequest struct {
	Version string     `json:"version"`
	Rules   []RuleView `json:"rules"`
}

// Register mounts the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/approvals", h.list)
	mux.HandleFunc("GET /api/approvals/{id}", h.get)
	mux.HandleFunc("POST /api/approvals/{id}/approve", h.decide(true))
	mux.HandleFunc("POST /api/approvals/{id}/reject", h.decide(false))
	mux.HandleFunc("POST /api/tasks/{id}/review/rework", h.rework) // KIN-516
	mux.HandleFunc("GET /api/projects/{id}/risk-policy", h.policy)
	mux.HandleFunc("PUT /api/projects/{id}/risk-policy", h.setPolicy)
	mux.HandleFunc("POST /api/projects/{id}/risk-policy/reset", h.resetPolicy) // KIN-597
	mux.HandleFunc("GET /api/tasks/{id}/revisions/{n}", h.revision)
	mux.HandleFunc("GET /api/projects/{id}/autonomy", h.autonomy)
	mux.HandleFunc("PUT /api/projects/{id}/autonomy", h.setAutonomy)
	mux.HandleFunc("PUT /api/projects/{id}/autonomy/pause", h.setPause)
	mux.HandleFunc("GET /api/tasks/{id}/autonomy", h.taskAutonomy)
	mux.HandleFunc("PUT /api/tasks/{id}/autonomy", h.setAskMe)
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
	switch {
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner may do this")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, domain.ErrStaleRevision):
		httpx.WriteError(w, http.StatusConflict, "stale_revision", "the plan revision is no longer current")
	case errors.Is(err, domain.ErrHiddenText):
		httpx.WriteError(w, http.StatusConflict, "hidden_text",
			"the plan has hidden characters and cannot be approved. Reject it, then request a new plan on the task page.")
	case errors.Is(err, domain.ErrAlreadyDecided), errors.Is(err, app.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "already_decided", "the approval was already decided")
	case errors.Is(err, domain.ErrPolicyChanged):
		httpx.WriteError(w, http.StatusConflict, "policy_changed", "the risk policy was changed meanwhile; read it again")
	case errors.Is(err, domain.ErrReworkExhausted):
		httpx.WriteError(w, http.StatusConflict, "rework_exhausted", "no rework round is left; merge or reject")
	case errors.Is(err, domain.ErrNotReady):
		httpx.WriteError(w, http.StatusConflict, "not_ready", "the task is not ready for this decision")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("approvals API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func approvalView(a domain.Approval, project string) ApprovalView {
	v := ApprovalView{ID: a.ID, ProjectID: a.ProjectID, ProjectName: project, TaskID: a.TaskID, TaskTitle: a.TaskTitle,
		PlanRevision: a.Revision, PlanHash: a.PlanHash, Scope: string(a.Scope), Reason: string(a.Reason),
		StepKey: a.StepKey, Paths: a.Paths, Risk: string(a.Risk), ProposedRisk: string(a.ProposedRisk),
		Findings: make([]FindingView, 0, len(a.Findings)), State: string(a.State), Approver: a.Approver,
		Comment: a.Comment, RequestedAt: a.RequestedAt, DecidedAt: a.DecidedAt}
	if v.Paths == nil {
		v.Paths = []string{}
	}
	if r := a.Resolution; r != nil {
		v.Resolution = &ResolutionView{Repository: r.Repository, Round: r.Round, Summary: r.Summary, Tests: r.Tests,
			Reviewed: r.Reviewed, Beyond: r.Beyond}
	}
	for _, f := range a.Findings {
		v.Findings = append(v.Findings, FindingView{Category: string(f.Category), Risk: string(f.Risk),
			Pattern: f.Pattern, Repository: f.Repository, Path: f.Path})
	}
	return v
}

func orEmpty(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func revisionView(r app.RevisionRef) RevisionView {
	v := RevisionView{Number: r.Number, Hash: r.Hash, Risk: string(r.Risk), CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
		Plan: PlanView{Summary: r.Plan.Summary, Risk: string(r.Plan.Risk), MaxParallel: r.Plan.MaxParallel,
			Steps: make([]StepView, 0, len(r.Plan.Steps)), Tests: orEmpty(r.Plan.Tests),
			Contracts: orEmpty(r.Plan.Contracts), Migrations: orEmpty(r.Plan.Migrations), Docs: orEmpty(r.Plan.Docs),
			Repositories: []PlanRepositoryView{}}}
	for _, x := range r.Plan.Repositories {
		v.Plan.Repositories = append(v.Plan.Repositories, PlanRepositoryView{Repository: x.Name, Why: x.Why})
	}
	for _, s := range r.Plan.Steps {
		v.Plan.Steps = append(v.Plan.Steps, StepView{Key: s.Key, Title: s.Title, Repository: s.Repository, Role: s.Role,
			Scope: orEmpty(s.Scope), DependsOn: orEmpty(s.DependsOn), Capabilities: orEmpty(s.Capabilities), Reads: orEmpty(s.Reads)})
	}
	return v
}

func changeViews(cs []domain.Change) []ChangeView {
	out := make([]ChangeView, 0, len(cs))
	for _, c := range cs {
		out = append(out, ChangeView{Kind: string(c.Kind), StepKey: c.StepKey, Field: c.Field, Before: c.Before,
			After: c.After, Added: orEmpty(c.Added), Removed: orEmpty(c.Removed)})
	}
	return out
}

func (h *Handler) revision(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		h.fail(w, domain.ErrNotFound)
		return
	}
	base := 0
	if q := r.URL.Query().Get("base"); q != "" {
		if base, err = strconv.Atoi(q); err != nil {
			h.fail(w, &domain.ValidationError{Field: "base", Code: "base_invalid"})
			return
		}
	}
	d, err := h.Service.RevisionDiff(r.Context(), p, r.PathValue("id"), n, base)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := RevisionDiffView{Task: TaskView{ID: d.Task.ID, Title: d.Task.Title, State: d.Task.State,
		PlanRevision: d.Task.PlanRevision}, Revision: revisionView(d.Revision), Changes: changeViews(d.Changes)}
	if d.Previous != nil {
		pv := revisionView(*d.Previous)
		out.Previous = &pv
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	q := app.ListQuery{TaskID: r.URL.Query().Get("taskId")}
	switch r.URL.Query().Get("state") {
	case "", "all":
	case "pending":
		q.States = []domain.State{domain.StatePending}
	case "decided":
		q.States = []domain.State{domain.StateApproved, domain.StateRejected, domain.StateSuperseded}
	default:
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "state_unknown", Field: "state"})
		return
	}
	items, err := h.Service.List(r.Context(), p, q)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]ApprovalView, 0, len(items))
	for _, it := range items {
		v := approvalView(it.Approval, it.ProjectName)
		v.StartedByMember = it.Member
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	d, err := h.Service.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, detailView(d))
}

func detailView(d app.Detail) DetailView {
	approval := approvalView(d.Approval, d.ProjectName)
	approval.StartedByMember = d.Member
	out := DetailView{Approval: approval,
		Task:     TaskView{ID: d.Task.ID, Title: d.Task.Title, State: d.Task.State, PlanRevision: d.Task.PlanRevision},
		Revision: revisionView(d.Revision), Changes: changeViews(d.Changes),
		Related: make([]ApprovalView, 0, len(d.Related)), CanDecide: d.CanDecide, Fingerprint: d.Fingerprint}
	if d.Previous != nil {
		pv := revisionView(*d.Previous)
		out.Previous = &pv
	}
	for _, a := range d.Related {
		out.Related = append(out.Related, approvalView(a, d.ProjectName))
	}
	return out
}

func (h *Handler) decide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		var req DecisionRequest
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		in := app.DecideInput{Approve: approve, Revision: req.PlanRevision, PlanHash: req.PlanHash, Comment: req.Comment, Reviewed: req.Reviewed}
		decide := func(w http.ResponseWriter, r *http.Request) {
			a, err := h.Service.Decide(r.Context(), p, r.PathValue("id"), in)
			if err != nil {
				h.fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, approvalView(a, ""))
		}
		// KIN-441: approving at L2/L3 needs a step-up bound to the approval and its plan hash; a refusal comes first.
		a, needsStepUp, err := h.Service.CheckDecide(r.Context(), p, r.PathValue("id"), in)
		switch {
		case err != nil:
			h.fail(w, err)
		case needsStepUp:
			h.confirmed(w, r, approvalScope(a), decide)
		default:
			decide(w, r)
		}
	}
}

// ApprovalScope is the step-up scope of approving an L2 approval: its id and the plan hash it binds (KIN-441). The
// identity policy makes it sensitive, so one confirmation covers the Owner's L2 approvals for five minutes.
func ApprovalScope(id, planHash string) string { return "approval:" + stepupscope.Target(id, planHash) }

// ApprovalL3Scope is the step-up scope of approving an L3 approval. The identity policy makes it dangerous: single
// use and bound to exactly this approval and plan hash, so a replanned or another L3 plan always asks again.
func ApprovalL3Scope(id, planHash string) string {
	return "approval_critical:" + stepupscope.Target(id, planHash)
}

// approvalScope is the step-up scope of approving a, by its risk.
func approvalScope(a domain.Approval) string {
	if a.Risk == domain.RiskL3 {
		return ApprovalL3Scope(a.ID, a.PlanHash)
	}
	return ApprovalScope(a.ID, a.PlanHash)
}

func policyView(v app.PolicyView) PolicyView {
	return PolicyView{Custom: v.Custom, Rules: ruleViews(v.Policy), Defaults: ruleViews(domain.DefaultPolicy()),
		Version: v.Version, MaxPatterns: domain.MaxPatterns,
		DefaultsVersion: domain.DefaultPolicy().Version(false)}
}

func ruleViews(p domain.Policy) []RuleView {
	out := make([]RuleView, 0, len(p.Rules))
	for _, r := range p.Rules {
		v := RuleView{Category: string(r.Category), Risk: string(r.Risk), Patterns: orEmpty(r.Patterns)}
		for _, x := range r.Suspect() {
			v.Suspect = append(v.Suspect, SuspectView{Pattern: x.Pattern, Code: x.Code})
		}
		out = append(out, v)
	}
	return out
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

func (h *Handler) setPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PolicyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	rules := make([]domain.Rule, 0, len(req.Rules))
	for _, x := range req.Rules {
		rules = append(rules, domain.Rule{Category: domain.Category(x.Category), Risk: domain.Risk(x.Risk), Patterns: x.Patterns})
	}
	id := r.PathValue("id")
	if err := h.Service.CheckSetPolicy(r.Context(), p, id, req.Version, rules); err != nil { // before the step-up
		h.fail(w, err)
		return
	}
	h.confirmed(w, r, RiskPolicyScope(id), func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetPolicy(r.Context(), p, id, req.Version, rules)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, policyView(v))
	})
}

// PolicyResetRequest is the body of POST /api/projects/{id}/risk-policy/reset.
type PolicyResetRequest struct {
	Version string `json:"version"`
	// DefaultsVersion is the view's: the defaults the person was shown.
	DefaultsVersion string `json:"defaultsVersion"`
}

// resetPolicy returns the project to the default rules, confirmed like a change of them (KIN-597).
func (h *Handler) resetPolicy(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PolicyResetRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if err := h.Service.CheckResetPolicy(r.Context(), p, id, req.Version, req.DefaultsVersion); err != nil { // before the step-up
		h.fail(w, err)
		return
	}
	h.confirmed(w, r, RiskPolicyScope(id), func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.ResetPolicy(r.Context(), p, id, req.Version, req.DefaultsVersion)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, policyView(v))
	})
}

// RiskPolicyScope is the step-up scope of changing project projectID's risk policy (KIN-441): sensitive, in the
// autonomy family, since the policy decides what agents do without asking.
func RiskPolicyScope(projectID string) string { return "risk_policy:" + stepupscope.Target(projectID) }
