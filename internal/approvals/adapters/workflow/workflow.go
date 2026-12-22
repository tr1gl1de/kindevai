// Package workflow connects the approvals context with the workflow context through the workflow's app API, in
// both directions: Port is the approvals app's Workflow port; Hooks implements the workflow's RiskPolicy and
// Events ports with the approvals use cases. Types and errors are translated here, so neither context imports
// the other's app or domain packages.
package workflow

import (
	"context"
	"errors"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	wfapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	wf "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// translate maps workflow errors to approvals errors.
func translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, wf.ErrNotFound):
		return errors.Join(domain.ErrNotFound, err)
	case errors.Is(err, wf.ErrStaleRevision), errors.Is(err, wf.ErrStaleFence):
		return errors.Join(domain.ErrStaleRevision, err)
	case errors.Is(err, wf.ErrHiddenText):
		return errors.Join(domain.ErrHiddenText, err)
	case errors.Is(err, wf.ErrReworkBudgetExhausted):
		return errors.Join(domain.ErrReworkExhausted, err)
	case errors.Is(err, wf.ErrInvalidTransition), errors.Is(err, wf.ErrAttemptUnknown):
		return errors.Join(domain.ErrNotReady, err)
	}
	return err
}

// Snapshot converts a workflow plan to the approvals view of it.
func Snapshot(p wf.Plan) domain.PlanSnapshot {
	out := domain.PlanSnapshot{Summary: p.Summary, Risk: domain.Risk(p.Risk), MaxParallel: p.MaxParallel,
		Steps: make([]domain.StepSnapshot, 0, len(p.Steps)), Tests: p.Tests, Contracts: p.Contracts,
		Migrations: p.Migrations, Docs: p.Docs}
	for _, s := range p.Steps {
		out.Steps = append(out.Steps, domain.StepSnapshot{Key: s.Key, Title: s.Title, Repository: s.Repository,
			Role: s.Role, Scope: s.Scope, DependsOn: s.DependsOn, Capabilities: s.Capabilities, Reads: s.Reads})
	}
	for _, name := range p.TouchedRepositories() {
		out.Repositories = append(out.Repositories, domain.RepositorySnapshot{Name: name, Why: p.RepositoryReason(name)})
	}
	return out
}

func taskRef(t wf.Task) app.TaskRef {
	return app.TaskRef{ID: t.ID, ProjectID: t.ProjectID, Title: t.Title, State: string(t.State), PlanRevision: t.PlanRevision}
}

func revisionRef(r wf.PlanRevision) app.RevisionRef {
	return app.RevisionRef{Number: r.Number(), Hash: r.Hash(), Risk: domain.Risk(r.Risk()), Plan: Snapshot(r.Plan()),
		CreatedBy: r.CreatedBy(), CreatedAt: r.CreatedAt(),
		HiddenText: r.Plan().HasHiddenText()}
}

// Port implements app.Workflow on the workflow service.
type Port struct{ Svc *wfapp.Service }

func (p Port) Task(ctx context.Context, id string) (app.TaskRef, error) {
	t, err := p.Svc.Task(ctx, id)
	return taskRef(t), translate(err)
}

func (p Port) Revision(ctx context.Context, taskID string, n int) (app.RevisionRef, error) {
	r, err := p.Svc.Revision(ctx, taskID, n)
	if err != nil {
		return app.RevisionRef{}, translate(err)
	}
	return revisionRef(r), nil
}

func (p Port) ApprovePlan(ctx context.Context, taskID string, n int, hash string) error {
	_, err := p.Svc.ApprovePlan(ctx, taskID, n, hash)
	return translate(err)
}

// RevokeBypass takes the permission bypass from the project's attempts that may no longer have it (KIN-479).
func (p Port) RevokeBypass(ctx context.Context, projectID string) error {
	return translate(p.Svc.RevokeBypass(ctx, projectID))
}

func (p Port) RejectPlan(ctx context.Context, taskID string, n int, hash string) error {
	_, err := p.Svc.RejectPlan(ctx, taskID, n, hash)
	return translate(err)
}

func (p Port) Step(ctx context.Context, stepID string) (app.StepRef, error) {
	info, err := p.Svc.StepInfo(ctx, stepID)
	if err != nil {
		return app.StepRef{}, translate(err)
	}
	ps, ok := info.PlanStep()
	if !ok {
		return app.StepRef{}, domain.ErrNotFound
	}
	return app.StepRef{StepID: stepID, TaskID: info.Task.ID, Key: ps.Key, Repository: ps.Repository,
		Revision: info.Revision.Number(), PlanHash: info.Revision.Hash(), Risk: domain.Risk(info.Revision.Risk()),
		Scope: ps.Scope}, nil
}

func (p Port) HoldStep(ctx context.Context, stepID, runnerID string, fence int64, msg string) error {
	return translate(p.Svc.HoldStep(ctx, stepID, runnerID, fence, msg))
}

func (p Port) ResumeStep(ctx context.Context, stepID string) error {
	return translate(p.Svc.ResumeHeldStep(ctx, stepID))
}

// ReopenForRework sends the VERIFYING task back to implementation with the Owner's comment (KIN-516).
func (p Port) ReopenForRework(ctx context.Context, taskID string, rev int, comment string) error {
	_, err := p.Svc.ReopenForRework(ctx, taskID, rev, comment)
	return translate(err)
}

func (p Port) CancelTask(ctx context.Context, taskID, reason string) error {
	_, err := p.Svc.CancelTask(ctx, taskID, reason)
	return translate(err)
}

// Hooks implements the workflow's RiskPolicy and Events ports with the approvals service.
type Hooks struct{ Svc *app.Service }

// EffectiveRisk runs the Policy Evaluator on the plan.
func (h Hooks) EffectiveRisk(ctx context.Context, projectID string, plan wf.Plan) (wf.Risk, error) {
	r, err := h.Svc.EffectiveRisk(ctx, projectID, Snapshot(plan))
	return wf.Risk(r), err
}

func planEvent(t wf.Task, rev wf.PlanRevision) app.PlanEvent {
	return app.PlanEvent{TaskID: t.ID, ProjectID: t.ProjectID, TaskTitle: t.Title, Revision: rev.Number(),
		PlanHash: rev.Hash(), Risk: domain.Risk(rev.Risk()), Plan: Snapshot(rev.Plan())}
}

// PlanAccepted requests the approvals of the new revision and supersedes older ones.
func (h Hooks) PlanAccepted(ctx context.Context, t wf.Task, rev wf.PlanRevision) error {
	return h.Svc.PlanAccepted(ctx, planEvent(t, rev))
}

// TaskStarted remembers a member who starts the task: the Owner then decides its start and merge (KIN-384).
func (h Hooks) TaskStarted(ctx context.Context, t wf.Task, userID string) error {
	return h.Svc.TaskStarted(ctx, t.ProjectID, t.ID, userID)
}

// PlanNeedsOwner, RequestStart and AuthorizeStart implement the workflow's StartGate (KIN-291).
func (h Hooks) PlanNeedsOwner(ctx context.Context, t wf.Task, rev wf.PlanRevision) (bool, error) {
	return h.Svc.PlanNeedsOwner(ctx, planEvent(t, rev))
}

// RequestStart asks the Owner to approve the plan revision.
func (h Hooks) RequestStart(ctx context.Context, t wf.Task, rev wf.PlanRevision) error {
	return h.Svc.RequestStart(ctx, planEvent(t, rev))
}

// AuthorizeStart decides whether the plan revision may run now.
func (h Hooks) AuthorizeStart(ctx context.Context, t wf.Task, rev wf.PlanRevision) (wfapp.StartDecision, error) {
	d, err := h.Svc.AuthorizeStart(ctx, planEvent(t, rev))
	return wfapp.StartDecision(d), err
}

// PendingMerge tells the task chat's review card which merge waits for the Owner, and what to review it by (KIN-516).
func (h Hooks) PendingMerge(ctx context.Context, taskID string) (wfapp.PendingMerge, bool, error) {
	m, ok, err := h.Svc.MergeReview(ctx, taskID)
	return wfapp.PendingMerge{ApprovalID: m.Approval.ID, Revision: m.Approval.Revision, PlanHash: m.Approval.PlanHash,
		Risk: string(m.Risk), Fingerprint: m.Fingerprint, Sensitive: m.Sensitive, Outside: m.Outside}, ok, err
}

// AuthorizeMerge, MayMergeWithoutCI, Merged and AutoActions implement the workflow's IntegrateGate.
func (h Hooks) AuthorizeMerge(ctx context.Context, taskID string) (wfapp.MergeGrant, error) {
	g, err := h.Svc.AuthorizeMerge(ctx, taskID)
	out := wfapp.MergeGrant{Basis: string(g.Basis), Paused: g.Paused}
	if g.Basis == app.MergeByAutonomy {
		out.Autonomy = &wfapp.Allowance{By: g.Setting.By, At: g.Setting.At}
	}
	return out, err
}

// AutonomyPaused reports the pause of the task's project.
func (h Hooks) AutonomyPaused(ctx context.Context, taskID string) (bool, error) {
	return h.Svc.AutonomyPaused(ctx, taskID)
}

// MayMergeWithoutCI returns the setting that allows merging into a repository without CI.
func (h Hooks) MayMergeWithoutCI(ctx context.Context, taskID, repository string) (*wfapp.Allowance, error) {
	s, ok, err := h.Svc.MayMergeWithoutCI(ctx, taskID, repository)
	if err != nil || !ok {
		return nil, err
	}
	return &wfapp.Allowance{By: s.By, At: s.At}, nil
}

// MayOpenReleasePR returns the setting that wants a pull request into main/master after a merge (KIN-292).
func (h Hooks) MayOpenReleasePR(ctx context.Context, taskID, repository string) (*wfapp.Allowance, error) {
	s, ok, err := h.Svc.MayOpenReleasePR(ctx, taskID, repository)
	if err != nil || !ok {
		return nil, err
	}
	return &wfapp.Allowance{By: s.By, At: s.At}, nil
}

// MayBypassPermissions implements the workflow's PermissionGate (KIN-479): the Owner's CLI permission bypass switch.
func (h Hooks) MayBypassPermissions(ctx context.Context, taskID string, repositories []string) (bool, error) {
	return h.Svc.MayBypassPermissions(ctx, taskID, repositories)
}

// MayTakeRecommended implements the workflow's DecisionGate (KIN-482): the Owner's switch to take the agent's
// recommended option instead of waiting; nil when the Owner answers.
func (h Hooks) MayTakeRecommended(ctx context.Context, taskID string, repositories []string) (*wfapp.Allowance, error) {
	s, err := h.Svc.MayTakeRecommended(ctx, taskID, repositories)
	if err != nil || s == nil {
		return nil, err
	}
	return &wfapp.Allowance{By: s.By, At: s.At}, nil
}

// RecommendedTaken journals and audits the recommended option taken for a decision request (KIN-482).
func (h Hooks) RecommendedTaken(ctx context.Context, taskID, repository, decisionID, option string, revision int, risk string,
	by wfapp.Allowance) error {
	return h.Svc.RecommendedTaken(ctx, taskID, repository, decisionID, option, revision, domain.Risk(risk),
		domain.AutonomySetting{By: by.By, At: by.At})
}

// ReleasePROpened records the pull request into main/master.
func (h Hooks) ReleasePROpened(ctx context.Context, taskID, repository, head, url string, by wfapp.Allowance) error {
	return h.Svc.ReleasePROpened(ctx, taskID, repository, head, url, domain.AutonomySetting{By: by.By, At: by.At})
}

// Merged records a merge the project's autonomy allowed.
func (h Hooks) Merged(ctx context.Context, taskID, action, repository, head string, by wfapp.Allowance) error {
	return h.Svc.Merged(ctx, taskID, domain.AutoAction(action), repository, head,
		domain.AutonomySetting{By: by.By, At: by.At})
}

// AutoActions names what the platform did for the task without asking.
func (h Hooks) AutoActions(ctx context.Context, taskID string) ([]string, error) {
	as, err := h.Svc.AutoActions(ctx, taskID)
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, string(a))
	}
	return out, err
}

// AuthorizeResolution decides whether a step's conflict resolution may be merged (KIN-389).
func (h Hooks) AuthorizeResolution(ctx context.Context, taskID string, r wfapp.ResolutionRequest) (bool, string, error) {
	return h.Svc.AuthorizeResolution(ctx, app.ResolutionInput{TaskID: taskID, StepID: r.StepID, StepKey: r.StepKey,
		Repository: r.Repository, Files: r.Files, Resolution: domain.Resolution{Round: r.Resolution.Round,
			Summary: r.Resolution.Summary, Tests: r.Resolution.Tests, Reviewed: r.Resolution.Approved, Beyond: r.Resolution.Beyond}})
}

// MergedOnGitHub closes the approvals a merge on GitHub made moot (KIN-611).
func (h Hooks) MergedOnGitHub(ctx context.Context, taskID, stepID string, done bool) error {
	return h.Svc.MergedOnGitHub(ctx, taskID, stepID, done)
}

// TaskVerifying notifies the Owner of a pending integrate_dev approval of the task's revision (KIN-106).
func (h Hooks) TaskVerifying(ctx context.Context, t wf.Task) error {
	return h.Svc.TaskVerifying(ctx, t.ID, t.PlanRevision)
}

// TaskClosed supersedes the task's pending approvals.
func (h Hooks) TaskClosed(ctx context.Context, t wf.Task) error {
	return h.Svc.TaskClosed(ctx, t.ID)
}

var (
	_ app.Workflow        = Port{}
	_ wfapp.RiskPolicy    = Hooks{}
	_ wfapp.Events        = Hooks{}
	_ wfapp.StartGate     = Hooks{}
	_ wfapp.IntegrateGate = Hooks{}
)

// ChangedFiles is the files the task's agents changed for plan revision revision (KIN-514).
func (p Port) ChangedFiles(ctx context.Context, taskID string, revision int) ([]app.ChangedFiles, error) {
	cf, err := p.Svc.TaskChangedFiles(ctx, taskID, revision)
	if err != nil {
		return nil, translate(err)
	}
	out := make([]app.ChangedFiles, 0, len(cf))
	for _, c := range cf {
		out = append(out, app.ChangedFiles{Repository: c.Repository, Files: c.Files, Truncated: c.Truncated, Head: c.Head})
	}
	return out, nil
}
