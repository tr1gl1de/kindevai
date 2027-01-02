package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Agent autonomy (KIN-291, KB KIN-A-20). Each automatic action is decided when it happens (AuthorizeStart,
// AuthorizeMerge, MayMergeWithoutCI), from the setting stored then: a tighter setting, a pause or a task's "ask me"
// applies to tasks already running. A question the Owner was asked stays the Owner's: a pending or rejected approval
// is never answered by a setting made later. Only this file's setters and the chat's level setter (autonomy_chat.go)
// change the setting, for the platform Owner; nothing a task, a repository or a CLI says reaches them.

// Audit event kinds of agent autonomy.
const (
	KindAutonomyUpdated         = "autonomy.updated"
	KindAutonomyPaused          = "autonomy.paused"
	KindAutonomyResumed         = "autonomy.resumed"
	KindAutonomyAskOn           = "autonomy.task_ask_on"
	KindAutonomyAskOff          = "autonomy.task_ask_off"
	KindAutonomyStarted         = "autonomy.started"
	KindAutonomyMerged          = "autonomy.merged"
	KindAutonomyMergedWithoutCI = "autonomy.merged_without_ci"
	KindAutonomyReleasePR       = "autonomy.release_pr"
	// KindAutonomyDecided: the agent's recommended option was taken for its decision request by the setting (KIN-482).
	KindAutonomyDecided = "autonomy.decided"
	// KindAutonomyCIDefaultChanged is written once per project by migration 0094 (KIN-436): a repository without CI
	// checks is merged from now on; details requireCi names the scopes that keep requiring CI.
	KindAutonomyCIDefaultChanged = "autonomy.ci_default_changed"
)

// NoCIChecksConfigured is why a merge did not wait for CI (KIN-436): the repository has no CI checks at all.
const NoCIChecksConfigured = "no CI checks configured"

var autoActionKinds = map[domain.AutoAction]string{
	domain.AutoStart:          KindAutonomyStarted,
	domain.AutoMerge:          KindAutonomyMerged,
	domain.AutoMergeWithoutCI: KindAutonomyMergedWithoutCI,
	domain.AutoReleasePR:      KindAutonomyReleasePR,
	domain.AutoDecision:       KindAutonomyDecided,
}

// AutonomyStore stores the autonomy settings; every method runs on the caller's transaction (db.Conn).
type AutonomyStore interface {
	Autonomy(ctx context.Context, projectID string) (domain.ProjectAutonomy, error) // the zero value when never set
	SaveAutonomy(ctx context.Context, projectID string, a domain.ProjectAutonomy) error
	Pause(ctx context.Context, projectID string) (*domain.Hold, error) // nil: not paused
	SetPause(ctx context.Context, projectID string, h *domain.Hold) error
	AskMe(ctx context.Context, taskID string) (*domain.Hold, error) // nil: the project's setting applies
	SetAskMe(ctx context.Context, taskID string, h *domain.Hold) error
	// MemberTask says which member started the task last; nil: nobody but the Owner and the project's admins did.
	MemberTask(ctx context.Context, taskID string) (*domain.Hold, error)
	SetMemberTask(ctx context.Context, taskID string, h domain.Hold) error
	// MemberTasks are the MemberTask of those of the tasks that have one.
	MemberTasks(ctx context.Context, taskIDs []string) (map[string]domain.Hold, error)
	// MemberPermit lets the project's autonomy answer for members' tasks too; nil: the Owner is asked.
	MemberPermit(ctx context.Context, projectID string) (*domain.Hold, error)
	SetMemberPermit(ctx context.Context, projectID string, h *domain.Hold) error
	// AddAutoAction keeps an action once per task revision, repository and head.
	AddAutoAction(ctx context.Context, r domain.AutoActionRecord) error
	AutoActions(ctx context.Context, taskID string) ([]domain.AutoActionRecord, error) // oldest first
}

// RepositoryFact is a registered repository. Public is nil until GitHub was asked.
type RepositoryFact struct {
	Name   string
	Public *bool
}

// ProjectFacts is what other contexts know about a project.
type ProjectFacts interface {
	Repositories(ctx context.Context, projectID string) ([]RepositoryFact, error)
	// ExternalTracker reports a project whose tasks come from a tracker the platform does not control access to.
	ExternalTracker(ctx context.Context, projectID string) (bool, error)
}

// rules is what applies to one task at this moment.
type rules struct {
	setting domain.AutonomySetting // of the plan's repositories
	paused  bool
	askMe   bool // the Owner holds this task, or a member started it without the project's permit
	// permit is the permit a member's task runs under; nil for everybody else's tasks.
	permit *domain.Hold
}

// allowedBy is the setting that answers for a step the risk policy alone would allow, when a member started the task.
func (r rules) allowedBy() domain.AutonomySetting {
	return domain.AutonomySetting{Autonomy: r.setting.Autonomy, ByID: r.permit.ByID, By: r.permit.By, At: r.permit.At}
}

// ownerStarts and ownerMerges report a step the Owner has to approve. A pause is not a question: it holds.
// KIN-514: a start is never asked about at any risk unless the Owner holds the task ("ask me"); the setting's Start
// field is still stored and read, but it no longer decides.
func (r rules) ownerStarts(domain.Risk) bool {
	return r.askMe
}

// ownerMerges: With review (Merge off) waits for the Owner at every risk; in Full the risk still gates it: a change at
// L2 or higher by the project's risk policy waits for the Owner's review before it is merged into dev (KIN-514).
func (r rules) ownerMerges(risk domain.Risk) bool {
	return r.askMe || !r.setting.Merge || risk.RequiresApproval()
}

func (s *Service) rulesFor(ctx context.Context, projectID, taskID string, plan domain.PlanSnapshot) (rules, error) {
	repos := make([]string, 0, len(plan.Steps))
	for _, st := range plan.Steps {
		repos = append(repos, st.Repository)
	}
	return s.rulesForRepositories(ctx, projectID, taskID, repos...)
}

func (s *Service) rulesForRepositories(ctx context.Context, projectID, taskID string, repos ...string) (rules, error) {
	if s.Autonomy == nil {
		return rules{}, nil
	}
	a, err := s.Autonomy.Autonomy(ctx, projectID)
	if err != nil {
		return rules{}, fmt.Errorf("loading agent autonomy: %w", err)
	}
	pause, err := s.Autonomy.Pause(ctx, projectID)
	if err != nil {
		return rules{}, fmt.Errorf("loading autonomy pause: %w", err)
	}
	ask, err := s.Autonomy.AskMe(ctx, taskID)
	if err != nil {
		return rules{}, fmt.Errorf("loading the task's autonomy: %w", err)
	}
	permit, held, err := s.memberRule(ctx, projectID, taskID)
	if err != nil {
		return rules{}, err
	}
	return rules{setting: a.For(repos...), paused: pause != nil, askMe: ask != nil || held, permit: permit}, nil
}

// currentPlan is the task's current plan revision as an event.
func (s *Service) currentPlan(ctx context.Context, taskID string) (PlanEvent, error) {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return PlanEvent{}, err
	}
	rev, err := s.Workflow.Revision(ctx, taskID, t.PlanRevision)
	if err != nil {
		return PlanEvent{}, err
	}
	return PlanEvent{TaskID: t.ID, ProjectID: t.ProjectID, TaskTitle: t.Title, Revision: rev.Number, PlanHash: rev.Hash,
		Risk: rev.Risk, Plan: rev.Plan}, nil
}

// ownerAnswer is the Owner's decision on the plan revision and scope, or StatePending while it is asked; "" when the
// Owner was not asked. A rejection outweighs an approval.
// fp is the fingerprint of the changes now (KIN-514): an approval bound to other changes is stale and answers
// nothing; "" checks no binding.
func ownerAnswer(all []domain.Approval, ev PlanEvent, scope domain.Scope, fp string) domain.State {
	var out domain.State
	for _, a := range all {
		if a.Scope != scope || a.Reason != domain.ReasonPlan || a.Revision != ev.Revision || a.PlanHash != ev.PlanHash {
			continue
		}
		switch {
		case a.State == domain.StatePending:
			return domain.StatePending
		case a.State == domain.StateApproved && fp != "" && a.Reviewed != "" && a.Reviewed != fp:
			continue
		case a.ByOwner() && out != domain.StateRejected:
			out = a.State
		}
	}
	return out
}

// PlanNeedsOwner reports whether the plan revision waits for the Owner before it may run.
func (s *Service) PlanNeedsOwner(ctx context.Context, ev PlanEvent) (bool, error) {
	all, err := s.Repo.ForTask(ctx, ev.TaskID)
	if err != nil {
		return false, fmt.Errorf("loading approvals: %w", err)
	}
	switch ownerAnswer(all, ev, domain.ScopeExecute, "") {
	case domain.StateApproved:
		return false, nil
	case domain.StatePending, domain.StateRejected: // a rejected plan never runs because of a later setting
		return true, nil
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	return st.ownerStarts(ev.Risk), err
}

// RequestStart asks the Owner to approve the plan revision unless they are asked already.
func (s *Service) RequestStart(ctx context.Context, ev PlanEvent) error {
	all, err := s.Repo.ForTask(ctx, ev.TaskID)
	if err != nil {
		return fmt.Errorf("loading approvals: %w", err)
	}
	if ownerAnswer(all, ev, domain.ScopeExecute, "") == domain.StatePending {
		return nil
	}
	return s.requestPlan(ctx, ev, domain.ScopeExecute, s.now(), true)
}

// StartDecision is the answer to "may this plan run now".
type StartDecision string

// Start decisions.
const (
	StartAllowed       StartDecision = "allowed"
	StartNeedsApproval StartDecision = "needs_approval" // the Owner has been asked
	StartPaused        StartDecision = "paused"
)

// AuthorizeStart decides, in the workflow's transaction, whether the plan revision may run now, and records a start
// the Owner did not approve.
func (s *Service) AuthorizeStart(ctx context.Context, ev PlanEvent) (StartDecision, error) {
	all, err := s.Repo.ForTask(ctx, ev.TaskID)
	if err != nil {
		return "", fmt.Errorf("loading approvals: %w", err)
	}
	answer := ownerAnswer(all, ev, domain.ScopeExecute, "")
	if answer == domain.StateApproved {
		return StartAllowed, nil
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	if err != nil {
		return "", err
	}
	switch {
	case answer != "" || st.ownerStarts(ev.Risk): // pending, or rejected: ask again
		return StartNeedsApproval, s.RequestStart(ctx, ev)
	case st.paused:
		return StartPaused, nil
	case st.permit != nil:
		return StartAllowed, s.acted(ctx, ev, domain.AutoStart, "", "", st.allowedBy())
	case !ev.Risk.RequiresApproval() || !st.setting.Start:
		// KIN-514: the Start switch no longer decides; it is credited only where the Owner switched it on, so a plain
		// start leaves no misleading "allowed by the setting" record.
		return StartAllowed, nil
	}
	return StartAllowed, s.acted(ctx, ev, domain.AutoStart, "", "", st.setting)
}

// MergeBasis says who allowed a merge.
type MergeBasis string

// Merge bases.
const (
	MergeByOwner      MergeBasis = "owner"
	MergeByRiskPolicy MergeBasis = "risk_policy"
	MergeByAutonomy   MergeBasis = "autonomy"
)

// MergeGrant is the merge gate's answer; Basis is "" when the merge must not happen now.
type MergeGrant struct {
	Basis   MergeBasis
	Paused  bool                   // held by the project's pause rather than a missing approval
	Setting domain.AutonomySetting // MergeByAutonomy: the setting that allowed it
}

// AuthorizeMerge decides, in the workflow's transaction, whether the task's current plan revision may be merged into
// the integration branch now: approved by the Owner, granted by the risk policy (L0/L1) or by the project's
// autonomy. A merge that needs the Owner is requested from them.
func (s *Service) AuthorizeMerge(ctx context.Context, taskID string) (MergeGrant, error) {
	ev, err := s.currentPlan(ctx, taskID)
	if err != nil {
		return MergeGrant{}, err
	}
	all, err := s.Repo.ForTask(ctx, taskID)
	if err != nil {
		return MergeGrant{}, fmt.Errorf("loading approvals: %w", err)
	}
	ms, err := s.mergeRisk(ctx, ev)
	if err != nil {
		return MergeGrant{}, err
	}
	risk := ms.Risk
	// An approval is for the changes the Owner reviewed (KIN-514): after a new round it is stale and asks again.
	switch ownerAnswer(all, ev, domain.ScopeIntegrateDev, ms.Fingerprint) {
	case domain.StateApproved:
		return MergeGrant{Basis: MergeByOwner}, nil
	case domain.StatePending:
		for _, a := range all {
			if err := s.refreshPending(ctx, a, ev); err != nil {
				return MergeGrant{}, err
			}
		}
		return MergeGrant{}, nil
	case domain.StateRejected:
		return MergeGrant{}, nil
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	if err != nil {
		return MergeGrant{}, err
	}
	switch {
	case st.ownerMerges(risk):
		return MergeGrant{}, s.requestPlan(ctx, ev, domain.ScopeIntegrateDev, s.now(), true)
	case st.paused:
		return MergeGrant{Paused: true}, nil
	case risk.IntegrateDevAutoApproved() && st.permit != nil:
		return MergeGrant{Basis: MergeByAutonomy, Setting: st.allowedBy()}, nil
	case risk.IntegrateDevAutoApproved():
		return MergeGrant{Basis: MergeByRiskPolicy}, nil
	}
	return MergeGrant{Basis: MergeByAutonomy, Setting: st.setting}, nil
}

// AutonomyPaused reports the pause of the task's project; unlike AuthorizeMerge it asks and records nothing.
func (s *Service) AutonomyPaused(ctx context.Context, taskID string) (bool, error) {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return false, err
	}
	pause, err := s.Autonomy.Pause(ctx, t.ProjectID)
	return pause != nil, err
}

// MayMergeWithoutCI reports whether the task's work may be merged into the repository although it has no CI at all,
// and the setting that says so (KIN-436: by default, unless the setting requires CI; a default nobody set has no
// author). It never allows the merge itself: AuthorizeMerge still decides that. A pause or "ask me" keeps the Owner's.
func (s *Service) MayMergeWithoutCI(ctx context.Context, taskID, repository string) (domain.AutonomySetting, bool, error) {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return domain.AutonomySetting{}, false, err
	}
	st, err := s.rulesForRepositories(ctx, t.ProjectID, t.ID, repository)
	if err != nil || st.askMe || st.paused || st.setting.RequireCI {
		return domain.AutonomySetting{}, false, err
	}
	return st.setting, true, nil
}

// MayOpenReleasePR reports whether a pull request into main/master follows the task's merge into the repository, and
// the setting that says so.
func (s *Service) MayOpenReleasePR(ctx context.Context, taskID, repository string) (domain.AutonomySetting, bool, error) {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return domain.AutonomySetting{}, false, err
	}
	st, err := s.rulesForRepositories(ctx, t.ProjectID, t.ID, repository)
	if err != nil || st.askMe || st.paused || !st.setting.ReleasePR {
		return domain.AutonomySetting{}, false, err
	}
	return st.setting, true, nil
}

// MayBypassPermissions reports whether an implementer's AI CLI working on the task runs with its permission prompts off
// (KIN-479): every one of repositories (the one it works on and those it may read) must allow it, the strictest
// decides. Only the Owner's switch turns it on; a pause, the task's "ask me" or a member's task the Owner decides keep
// it off. The runner still grants it only inside the verified strict-egress sandbox and refuses the attempt elsewhere.
func (s *Service) MayBypassPermissions(ctx context.Context, taskID string, repositories []string) (bool, error) {
	if s.Autonomy == nil || len(repositories) == 0 {
		return false, nil
	}
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return false, err
	}
	st, err := s.rulesForRepositories(ctx, t.ProjectID, t.ID, repositories...)
	if err != nil {
		return false, err
	}
	return st.setting.Bypass && !st.askMe && !st.paused, nil
}

// MayTakeRecommended reports whether the agent's recommended option may be taken for the task's decision request
// instead of waiting for the Owner (KIN-482), and the setting that allows it (nil: the Owner answers). Every one of
// repositories (the step's and those it may read) must allow it, the strictest decides; a pause, the task's "ask me"
// or a member's task the Owner decides keep the question with the Owner. The workflow checks the rest: a choice with
// a recommendation on an L0/L1 plan only.
func (s *Service) MayTakeRecommended(ctx context.Context, taskID string, repositories []string) (*domain.AutonomySetting, error) {
	if s.Autonomy == nil || len(repositories) == 0 {
		return nil, nil
	}
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return nil, err
	}
	st, err := s.rulesForRepositories(ctx, t.ProjectID, t.ID, repositories...)
	if err != nil || !st.setting.AutoDecide || st.askMe || st.paused {
		return nil, err
	}
	return &st.setting, nil
}

// RecommendedTaken journals, in the workflow's transaction, the recommended option taken for the decision request
// (action decision, its id as the head) with the setting that allowed it, and audits it. revision and risk are those
// of the plan the request's run executes, as the workflow knows them (a newer revision may be current by then).
func (s *Service) RecommendedTaken(ctx context.Context, taskID, repository, decisionID, option string, revision int,
	risk domain.Risk, by domain.AutonomySetting) error {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return err
	}
	ev := PlanEvent{TaskID: t.ID, ProjectID: t.ProjectID, Revision: revision, Risk: risk}
	if err := s.Autonomy.AddAutoAction(ctx, domain.AutoActionRecord{ID: s.NewID(), ProjectID: ev.ProjectID, TaskID: ev.TaskID,
		Revision: ev.Revision, Action: domain.AutoDecision, Repository: repository, Head: decisionID, EnabledBy: by.By,
		EnabledAt: by.At, At: s.now()}); err != nil {
		return fmt.Errorf("recording an automatic action: %w", err)
	}
	d := map[string]string{"planRevision": fmt.Sprint(ev.Revision), "risk": string(ev.Risk), "enabledBy": by.By,
		"repository": repository, "decision": decisionID, "option": option}
	if !by.At.IsZero() {
		d["enabledAt"] = by.At.UTC().Format(time.RFC3339)
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindAutonomyDecided, ProjectID: ev.ProjectID,
		Subject: "task:" + ev.TaskID, Details: d})
}

// bypassLost reports a scope whose permission bypass old allowed and next does not: the project, or a repository
// by its own setting or the project's.
func bypassLost(old, next domain.ProjectAutonomy) bool {
	if old.Project.Bypass && !next.Project.Bypass {
		return true
	}
	for _, key := range unionKeys(old.Repositories, next.Repositories) {
		if old.For(key).Bypass && !next.For(key).Bypass {
			return true
		}
	}
	return false
}

// bypassGained reports a scope (the project, or a repository by its setting in force) whose bypass next switches on.
func bypassGained(v AutonomyView, next domain.ProjectAutonomy) bool {
	if next.Project.Bypass && !v.Project.Bypass {
		return true
	}
	for _, r := range v.Repositories {
		if next.For(r.Repository).Bypass && !r.InForce.Bypass {
			return true
		}
	}
	return false
}

// ReleasePROpened records, in the workflow's transaction, the pull request into main/master with the task's merge.
func (s *Service) ReleasePROpened(ctx context.Context, taskID, repository, head, url string, by domain.AutonomySetting) error {
	ev, err := s.currentPlan(ctx, taskID)
	if err != nil {
		return err
	}
	return s.actedAt(ctx, ev, domain.AutoReleasePR, repository, head, url, by)
}

// Merged records, in the workflow's transaction, a merge the project's autonomy allowed (action AutoMerge, or
// AutoMergeWithoutCI when it lifted the CI check) with the setting the gate used.
func (s *Service) Merged(ctx context.Context, taskID string, action domain.AutoAction, repository, head string,
	by domain.AutonomySetting) error {
	ev, err := s.currentPlan(ctx, taskID)
	if err != nil {
		return err
	}
	return s.acted(ctx, ev, action, repository, head, by)
}

// acted records an automatic action with the setting that allowed it.
func (s *Service) acted(ctx context.Context, ev PlanEvent, action domain.AutoAction, repository, head string,
	by domain.AutonomySetting) error {
	return s.actedAt(ctx, ev, action, repository, head, "", by)
}

func (s *Service) actedAt(ctx context.Context, ev PlanEvent, action domain.AutoAction, repository, head, url string,
	by domain.AutonomySetting) error {
	if err := s.Autonomy.AddAutoAction(ctx, domain.AutoActionRecord{ID: s.NewID(), ProjectID: ev.ProjectID, TaskID: ev.TaskID,
		Revision: ev.Revision, Action: action, Repository: repository, Head: head, URL: url, EnabledBy: by.By, EnabledAt: by.At,
		At: s.now()}); err != nil {
		return fmt.Errorf("recording an automatic action: %w", err)
	}
	d := map[string]string{"planRevision": fmt.Sprint(ev.Revision), "risk": string(ev.Risk), "enabledBy": by.By}
	if !by.At.IsZero() {
		d["enabledAt"] = by.At.UTC().Format(time.RFC3339)
	}
	if action == domain.AutoMergeWithoutCI {
		d["reason"] = NoCIChecksConfigured // KIN-436
		if by.At.IsZero() {
			d["enabledBy"] = "default" // nobody required CI: the project's default
		}
	}
	if repository != "" {
		d["repository"], d["head"] = repository, head
	}
	if url != "" {
		d["url"] = url
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: autoActionKinds[action],
		ProjectID: ev.ProjectID, Subject: "task:" + ev.TaskID, Details: d})
}

// AutoActions names what the platform did for the task without asking, each once, in order. Trusted.
func (s *Service) AutoActions(ctx context.Context, taskID string) ([]domain.AutoAction, error) {
	if s.Autonomy == nil {
		return nil, nil
	}
	rs, err := s.Autonomy.AutoActions(ctx, taskID)
	var out []domain.AutoAction
	for _, r := range rs {
		if !slices.Contains(out, r.Action) {
			out = append(out, r.Action)
		}
	}
	return out, err
}

// ExposureError: the setting lets unattended work reach a project outsiders can write to, and the caller did not
// confirm having read the warnings.
type ExposureError struct{ Missing []domain.Exposure }

func (e *ExposureError) Error() string { return fmt.Sprintf("unconfirmed warnings: %v", e.Missing) }

// RepositoryAutonomy is a repository's own setting (nil: the project's applies) and the one in force.
type RepositoryAutonomy struct {
	Repository string
	Own        *domain.AutonomySetting
	InForce    domain.AutonomySetting
}

// ExposureView is a warning with the repositories it is about.
type ExposureView struct {
	Code         domain.Exposure
	Repositories []string
}

// AutonomyView is a project's autonomy for the settings page.
type AutonomyView struct {
	Project      domain.AutonomySetting
	Repositories []RepositoryAutonomy
	Pause        *domain.Hold
	MemberPermit *domain.Hold // members' tasks follow the same setting (KIN-384); nil: the Owner is asked about each
	Exposures    []ExposureView
	CanEdit      bool
}

// ProjectAutonomy returns the project's setting to the Owner and the project's admins.
func (s *Service) ProjectAutonomy(ctx context.Context, p auth.Principal, projectID string) (AutonomyView, error) {
	pr, err := s.project(ctx, p, projectID)
	if err != nil {
		return AutonomyView{}, err
	}
	if !p.Owner && pr.Role != RoleProjectAdmin {
		return AutonomyView{}, domain.ErrForbidden
	}
	a, err := s.Autonomy.Autonomy(ctx, projectID)
	if err != nil {
		return AutonomyView{}, err
	}
	v := AutonomyView{Project: a.Project, CanEdit: p.Owner}
	if v.Pause, err = s.Autonomy.Pause(ctx, projectID); err != nil {
		return AutonomyView{}, err
	}
	if v.MemberPermit, err = s.Autonomy.MemberPermit(ctx, projectID); err != nil {
		return AutonomyView{}, err
	}
	repos, err := s.Facts.Repositories(ctx, projectID)
	if err != nil {
		return AutonomyView{}, err
	}
	public := ExposureView{Code: domain.ExposurePublicRepository}
	unknown := ExposureView{Code: domain.ExposureUnknownVisibility}
	for _, r := range repos {
		ra := RepositoryAutonomy{Repository: r.Name, InForce: a.For(r.Name)}
		if own, ok := a.Repositories[domain.RepositoryKey(r.Name)]; ok {
			ra.Own = &own
		}
		v.Repositories = append(v.Repositories, ra)
		switch {
		case r.Public == nil:
			unknown.Repositories = append(unknown.Repositories, r.Name)
		case *r.Public:
			public.Repositories = append(public.Repositories, r.Name)
		}
	}
	for _, e := range []ExposureView{public, unknown} {
		if len(e.Repositories) > 0 {
			v.Exposures = append(v.Exposures, e)
		}
	}
	external, err := s.Facts.ExternalTracker(ctx, projectID)
	if err != nil {
		return AutonomyView{}, err
	}
	if external {
		v.Exposures = append(v.Exposures, ExposureView{Code: domain.ExposureExternalTracker})
	}
	return v, nil
}

// AutonomyInput replaces a project's autonomy: a repository without an entry follows the project.
type AutonomyInput struct {
	Project      domain.Autonomy
	Repositories map[string]domain.Autonomy
	Acknowledged []domain.Exposure // the warnings the Owner was shown
	// MemberTasks: members' tasks follow this setting like everybody's, instead of asking the Owner (nil: unchanged).
	MemberTasks *bool
}

// CheckAutonomy refuses an input SetAutonomy would refuse, without changing anything: the API checks before it
// spends the Owner's step-up confirmation.
func (s *Service) CheckAutonomy(ctx context.Context, p auth.Principal, projectID string, in AutonomyInput) error {
	_, _, err := s.nextAutonomy(ctx, p, projectID, in)
	return err
}

// nextAutonomy is the project's autonomy now and as the input makes it; a setting that does not change keeps its
// author and date.
func (s *Service) nextAutonomy(ctx context.Context, p auth.Principal, projectID string, in AutonomyInput) (old, next domain.ProjectAutonomy, err error) {
	if !p.Owner {
		return old, next, domain.ErrForbidden
	}
	v, err := s.ProjectAutonomy(ctx, p, projectID)
	if err != nil {
		return old, next, err
	}
	old = domain.ProjectAutonomy{Project: v.Project, Repositories: map[string]domain.AutonomySetting{}}
	now := s.now()
	set := func(was domain.AutonomySetting, known bool, to domain.Autonomy) domain.AutonomySetting {
		if known && was.Autonomy == to {
			return was
		}
		return domain.AutonomySetting{Autonomy: to, ByID: p.UserID, By: p.Login, At: now}
	}
	next = domain.ProjectAutonomy{Project: set(v.Project, true, in.Project), Repositories: map[string]domain.AutonomySetting{}}
	given := map[string]domain.Autonomy{}
	for name, a := range in.Repositories {
		given[domain.RepositoryKey(name)] = a
	}
	for _, r := range v.Repositories {
		key := domain.RepositoryKey(r.Repository)
		var was domain.AutonomySetting
		if r.Own != nil {
			was, old.Repositories[key] = *r.Own, *r.Own
		}
		if a, ok := given[key]; ok {
			next.Repositories[key] = set(was, r.Own != nil, a)
			delete(given, key)
		}
	}
	if len(given) > 0 {
		return old, next, &domain.ValidationError{Field: "repositories", Code: "repository_unknown"}
	}
	old.MemberPermit, next.MemberPermit = v.MemberPermit, v.MemberPermit
	if on := in.MemberTasks; on != nil && *on != (v.MemberPermit != nil) {
		next.MemberPermit = nil
		if *on {
			next.MemberPermit = &domain.Hold{ByID: p.UserID, By: p.Login, At: now}
		}
	}
	loosens := old.MemberPermit == nil && next.MemberPermit != nil || more(old.Project.Autonomy, next.Project.Autonomy)
	for _, r := range v.Repositories {
		loosens = loosens || more(r.InForce.Autonomy, next.For(r.Repository).Autonomy)
	}
	if loosens {
		var missing []domain.Exposure
		for _, e := range v.Exposures {
			if !slices.Contains(in.Acknowledged, e.Code) {
				missing = append(missing, e.Code)
			}
		}
		// KIN-479: the bypass has its own warning, whatever else the project exposes.
		if bypassGained(v, next) && !slices.Contains(in.Acknowledged, domain.ExposureCLIPermissionBypass) {
			missing = append(missing, domain.ExposureCLIPermissionBypass)
		}
		if len(missing) > 0 {
			return old, next, &ExposureError{Missing: missing}
		}
	}
	return old, next, nil
}

// more reports a switch that is on in b and off in a (the CLI permission bypass and taking the agent's recommendation
// too), or CI that a requires and b does not.
func more(a, b domain.Autonomy) bool {
	return b.Start && !a.Start || b.Merge && !a.Merge || a.RequireCI && !b.RequireCI ||
		b.ReleasePR && !a.ReleasePR || b.Bypass && !a.Bypass || b.AutoDecide && !a.AutoDecide
}

// SetAutonomy replaces the project's autonomy (Owner only; the API asks for a step-up first). It applies to every
// action from now on, also of running tasks; approvals already requested stay with the Owner. A permission bypass
// switched off (KIN-479) is also taken back from attempts already given it: they are cancelled and run again without.
func (s *Service) SetAutonomy(ctx context.Context, p auth.Principal, projectID string, in AutonomyInput) (AutonomyView, error) {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		old, next, err := s.nextAutonomy(ctx, p, projectID, in)
		if err != nil {
			return err
		}
		d := map[string]string{}
		if old.Project.Autonomy != next.Project.Autonomy {
			d["project"] = describe(&old.Project) + " → " + describe(&next.Project)
		}
		var changed []string
		for _, key := range unionKeys(old.Repositories, next.Repositories) {
			o, hadOwn := old.Repositories[key]
			n, hasOwn := next.Repositories[key]
			if hadOwn == hasOwn && o.Autonomy == n.Autonomy {
				continue
			}
			changed = append(changed, key+": "+describeOwn(o, hadOwn)+" → "+describeOwn(n, hasOwn))
		}
		auditapp.AddList(d, "repositories", changed)
		if (old.MemberPermit == nil) != (next.MemberPermit == nil) {
			d["memberTasks"] = describePermit(old.MemberPermit) + " → " + describePermit(next.MemberPermit)
		}
		if len(d) == 0 {
			return nil
		}
		if len(in.Acknowledged) > 0 {
			var codes []string
			for _, e := range in.Acknowledged {
				codes = append(codes, string(e))
			}
			d["warningsShown"] = strings.Join(codes, ", ")
		}
		if err := s.Autonomy.SaveAutonomy(ctx, projectID, next); err != nil {
			return fmt.Errorf("saving agent autonomy: %w", err)
		}
		if err := s.Autonomy.SetMemberPermit(ctx, projectID, next.MemberPermit); err != nil {
			return fmt.Errorf("saving the members' permit: %w", err)
		}
		if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindAutonomyUpdated,
			ProjectID: projectID, Subject: "project:" + projectID, Details: d}); err != nil {
			return err
		}
		if bypassLost(old, next) { // KIN-479: attempts given the bypass that no longer may have it are taken back now
			return s.Workflow.RevokeBypass(ctx, projectID)
		}
		return nil
	})
	if err != nil {
		return AutonomyView{}, err
	}
	return s.ProjectAutonomy(ctx, p, projectID)
}

func unionKeys(a, b map[string]domain.AutonomySetting) []string {
	var out []string
	for k := range a {
		out = append(out, k)
	}
	for k := range b {
		out = append(out, k)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func describeOwn(a domain.AutonomySetting, own bool) string {
	if !own {
		return "as the project"
	}
	return describe(&a)
}

// describe lists the switches that are on, for the audit log.
func describe(a *domain.AutonomySetting) string {
	var on []string
	if a.Start {
		on = append(on, "start")
	}
	if a.Merge {
		on = append(on, "merge into dev")
	}
	if a.RequireCI {
		on = append(on, "require CI")
	}
	if a.ReleasePR {
		on = append(on, "pull request into main")
	}
	if a.Bypass {
		on = append(on, "CLI permission bypass in the sandbox")
	}
	if a.AutoDecide {
		on = append(on, "agent's recommended option on decisions")
	}
	if len(on) == 0 {
		return "ask"
	}
	return strings.Join(on, " + ")
}

// SetPause pauses or resumes the project's automatic starts and merges (Owner only). Pausing needs no step-up, so
// it works at once; the API asks for one to resume.
func (s *Service) SetPause(ctx context.Context, p auth.Principal, projectID string, paused bool) (AutonomyView, error) {
	if !p.Owner {
		return AutonomyView{}, domain.ErrForbidden
	}
	if _, err := s.project(ctx, p, projectID); err != nil {
		return AutonomyView{}, err
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		cur, err := s.Autonomy.Pause(ctx, projectID)
		if err != nil || (cur != nil) == paused {
			return err
		}
		kind, hold := KindAutonomyResumed, (*domain.Hold)(nil)
		if paused {
			kind, hold = KindAutonomyPaused, &domain.Hold{ByID: p.UserID, By: p.Login, At: s.now()}
		}
		if err := s.Autonomy.SetPause(ctx, projectID, hold); err != nil {
			return fmt.Errorf("saving autonomy pause: %w", err)
		}
		if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind, ProjectID: projectID,
			Subject: "project:" + projectID}); err != nil || !paused {
			return err
		}
		return s.Workflow.RevokeBypass(ctx, projectID) // KIN-479: a pause also takes the permission bypass back
	})
	if err != nil {
		return AutonomyView{}, err
	}
	return s.ProjectAutonomy(ctx, p, projectID)
}

// TaskAutonomyView is what the task page shows: what ran without asking and what applies to the rest.
type TaskAutonomyView struct {
	InForce domain.AutonomySetting // of the current plan's repositories; asks before there is a plan
	AskMe   *domain.Hold
	Pause   *domain.Hold
	// Member is the member who started the task; MemberHeld says that the Owner therefore decides its start and merge.
	Member     *domain.Hold
	MemberHeld bool
	Actions    []domain.AutoActionRecord
	CanEdit    bool
}

// TaskAutonomy returns the autonomy of a task p may see.
func (s *Service) TaskAutonomy(ctx context.Context, p auth.Principal, taskID string) (TaskAutonomyView, error) {
	t, err := s.visibleTask(ctx, p, taskID)
	if err != nil {
		return TaskAutonomyView{}, err
	}
	v := TaskAutonomyView{CanEdit: p.Owner}
	if t.PlanRevision > 0 {
		ev, err := s.currentPlan(ctx, taskID)
		if err != nil {
			return v, err
		}
		st, err := s.rulesFor(ctx, t.ProjectID, taskID, ev.Plan)
		if err != nil {
			return v, err
		}
		v.InForce = st.setting
	}
	if v.AskMe, err = s.Autonomy.AskMe(ctx, taskID); err != nil {
		return v, err
	}
	if v.Pause, err = s.Autonomy.Pause(ctx, t.ProjectID); err != nil {
		return v, err
	}
	if v.Member, err = s.Autonomy.MemberTask(ctx, taskID); err != nil {
		return v, err
	}
	if _, v.MemberHeld, err = s.memberRule(ctx, t.ProjectID, taskID); err != nil {
		return v, err
	}
	v.Actions, err = s.Autonomy.AutoActions(ctx, taskID)
	return v, err
}

func (s *Service) visibleTask(ctx context.Context, p auth.Principal, taskID string) (TaskRef, error) {
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return TaskRef{}, err
	}
	if _, err := s.project(ctx, p, t.ProjectID); err != nil {
		return TaskRef{}, err
	}
	return t, nil
}

// SetAskMe makes one task ask the Owner before it starts and merges, whatever the project allows, or lets it follow
// the project again (Owner only; the API asks for a step-up for the latter).
func (s *Service) SetAskMe(ctx context.Context, p auth.Principal, taskID string, on bool) (TaskAutonomyView, error) {
	t, err := s.visibleTask(ctx, p, taskID)
	if err != nil {
		return TaskAutonomyView{}, err
	}
	if !p.Owner {
		return TaskAutonomyView{}, domain.ErrForbidden
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		cur, err := s.Autonomy.AskMe(ctx, taskID)
		if err != nil || (cur != nil) == on {
			return err
		}
		kind, hold := KindAutonomyAskOff, (*domain.Hold)(nil)
		if on {
			kind, hold = KindAutonomyAskOn, &domain.Hold{ByID: p.UserID, By: p.Login, At: s.now()}
		}
		if err := s.Autonomy.SetAskMe(ctx, taskID, hold); err != nil {
			return fmt.Errorf("saving the task's autonomy: %w", err)
		}
		if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind, ProjectID: t.ProjectID,
			Subject: "task:" + taskID}); err != nil || !on {
			return err
		}
		return s.Workflow.RevokeBypass(ctx, t.ProjectID) // KIN-479: "ask me" also takes the permission bypass back
	})
	if err != nil {
		return TaskAutonomyView{}, err
	}
	return s.TaskAutonomy(ctx, p, taskID)
}

// CarryAskMe gives task to the "ask me on this one" of task from, when it has one: a card that runs again keeps asking
// (KIN-282). It only ever tightens, so whoever may start the card may cause it. Call it in the transaction that creates
// the task.
func (s *Service) CarryAskMe(ctx context.Context, from, to string) error {
	hold, err := s.Autonomy.AskMe(ctx, from)
	if err != nil || hold == nil {
		return err
	}
	t, err := s.Workflow.Task(ctx, to)
	if err != nil {
		return err
	}
	if err := s.Autonomy.SetAskMe(ctx, to, hold); err != nil {
		return fmt.Errorf("saving the task's autonomy: %w", err)
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindAutonomyAskOn, ProjectID: t.ProjectID,
		Subject: "task:" + to, Details: map[string]string{"from": from}})
}
