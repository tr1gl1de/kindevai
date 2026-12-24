// Package app holds the approvals use cases: the Policy Evaluator the workflow asks for a plan's effective risk,
// approval requests created when a plan revision is accepted, the Owner's decisions in the Approval Center, the
// approved-scope check of running steps and the project risk policy (KIN-24; KIN-A-12, KIN-A-14).
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Audit event kinds recorded by the approvals context.
const (
	KindRequested       = "approval.requested"
	KindGrantedByPolicy = "approval.granted_by_policy"
	KindApproved        = "approval.approved"
	KindRejected        = "approval.rejected"
	KindSuperseded      = "approval.superseded"
	KindReworked        = "approval.reworked" // KIN-516: the Owner sent the pull request back with a comment
	KindPolicyUpdated   = "risk_policy.updated"
	KindPolicyReset     = "risk_policy.reset" // KIN-597: the project follows DefaultPolicy again
)

// Outbox: the Owner is notified of a new pending approval. The Telegram adapter (KIN-40) registers the handler;
// until then the message waits in the dead-letter list and can be retried from there.
const (
	AdapterTelegram        = "telegram"
	TopicApprovalRequested = "telegram.approval_requested"
)

// Workflow task states the approvals context reacts to.
const (
	TaskAwaitingApproval = "AWAITING_APPROVAL"
	TaskRunning          = "RUNNING"
	TaskVerifying        = "VERIFYING"
)

// Project roles as the projects context reports them.
const (
	RoleOwner        = "owner"
	RoleProjectAdmin = "project_admin"
	RoleMember       = "member"
)

var (
	// ErrDuplicatePending: the task already has a pending approval of this scope (and step).
	ErrDuplicatePending = errors.New("a pending approval already exists")
	// ErrConflict: the approval changed since it was loaded (it is no longer pending).
	ErrConflict = errors.New("concurrent modification")
)

// Filter selects approvals for the list.
type Filter struct {
	AllProjects bool
	ProjectIDs  []string
	States      []domain.State // empty = all
	TaskID      string         // empty = all
	Limit       int
}

// Repository stores approvals and project policies; every method runs on the caller's transaction (db.Conn).
type Repository interface {
	Policy(ctx context.Context, projectID string) (domain.Policy, bool, error)
	SavePolicy(ctx context.Context, projectID string, p domain.Policy, updatedBy string, now time.Time) error
	DeletePolicy(ctx context.Context, projectID string) error
	Create(ctx context.Context, a domain.Approval) error // ErrDuplicatePending
	Get(ctx context.Context, id string) (domain.Approval, error)
	Save(ctx context.Context, a domain.Approval) error // only a pending approval changes; else ErrConflict
	// Refresh stores the risk and findings of a pending approval (KIN-514).
	Refresh(ctx context.Context, a domain.Approval) error
	ForTask(ctx context.Context, taskID string) ([]domain.Approval, error)
	List(ctx context.Context, f Filter) ([]domain.Approval, error) // newest first
	// PendingIn lists every pending approval of the projects, oldest first (KIN-244).
	PendingIn(ctx context.Context, projectIDs []string) ([]domain.Approval, error)
}

// TaskRef is a workflow task as the approvals context sees it.
type TaskRef struct {
	ID           string
	ProjectID    string
	Title        string
	State        string
	PlanRevision int
}

// RevisionRef is a stored plan revision.
type RevisionRef struct {
	Number     int
	Hash       string
	Risk       domain.Risk // effective
	Plan       domain.PlanSnapshot
	CreatedBy  string
	CreatedAt  time.Time
	HiddenText bool // the plan holds characters its reader cannot see: it is rejected, never approved (KIN-618)
}

// StepRef is an execution step with its approved scope.
type StepRef struct {
	StepID     string
	TaskID     string
	Key        string
	Repository string
	Revision   int
	PlanHash   string
	Risk       domain.Risk // the revision's effective (approved) risk
	Scope      []string
}

// Workflow is the workflow context's app API as approvals needs it. Errors: domain.ErrNotFound,
// domain.ErrStaleRevision (not the current revision/hash), domain.ErrNotReady (the task's state forbids it).
type Workflow interface {
	Task(ctx context.Context, id string) (TaskRef, error)
	Revision(ctx context.Context, taskID string, number int) (RevisionRef, error)
	ApprovePlan(ctx context.Context, taskID string, revision int, hash string) error
	RejectPlan(ctx context.Context, taskID string, revision int, hash string) error
	Step(ctx context.Context, stepID string) (StepRef, error)
	HoldStep(ctx context.Context, stepID, runnerID string, fence int64, msg string) error
	ResumeStep(ctx context.Context, stepID string) error // only a step held for approval
	CancelTask(ctx context.Context, taskID, reason string) error
	// ChangedFiles is what the task's agents really changed for the plan revision (KIN-514); nothing before it ran.
	ChangedFiles(ctx context.Context, taskID string, revision int) ([]ChangedFiles, error)
	// RevokeBypass takes the AI CLI's permission bypass from the project's attempts that may no longer have it
	// (KIN-479), in the caller's transaction.
	RevokeBypass(ctx context.Context, projectID string) error
	// ReopenForRework returns the VERIFYING task on revision rev to implementation with the Owner's comment (KIN-516),
	// in the caller's transaction; domain.ErrReworkExhausted when the rounds are used up.
	ReopenForRework(ctx context.Context, taskID string, rev int, comment string) error
}

// ChangedFiles are the files of one repository the agents changed; Truncated: the report was incomplete.
type ChangedFiles struct {
	Repository string
	Files      []string
	Truncated  bool
	Head       string // the step's latest head commit
}

// ProjectRef is a project visible to a user, with their role ("owner" for the platform Owner).
type ProjectRef struct {
	ID   string
	Name string
	Role string
}

// Projects is the projects context's app API as approvals needs it.
type Projects interface {
	Visible(ctx context.Context, p auth.Principal) ([]ProjectRef, error)
}

// AuditLog records audit events in the caller's transaction.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// Outbox stores outgoing messages in the caller's transaction.
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// TxRunner runs fn in one database transaction.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Service implements the approvals use cases.
type Service struct {
	Repo     Repository
	Workflow Workflow
	Projects Projects
	Tx       TxRunner
	Audit    AuditLog
	Outbox   Outbox
	// Autonomy stores what the platform may do without asking (KIN-291); nil: nothing beyond the risk policy. Facts
	// tells the settings page about the project's repositories and tracker.
	Autonomy AutonomyStore
	Facts    ProjectFacts
	Starters Starters // who starts tasks (KIN-384); required with Autonomy
	Now      func() time.Time
	NewID    func() string
}

func (s *Service) now() time.Time { return s.Now().UTC() }

func (s *Service) policy(ctx context.Context, projectID string) (domain.Policy, bool, error) {
	p, ok, err := s.Repo.Policy(ctx, projectID)
	if err != nil {
		return domain.Policy{}, false, fmt.Errorf("loading risk policy: %w", err)
	}
	if !ok {
		return domain.DefaultPolicy(), false, nil
	}
	return p, true, nil
}

// EffectiveRisk is the Policy Evaluator: the plan's proposed risk raised by the project's rules, never lowered.
func (s *Service) EffectiveRisk(ctx context.Context, projectID string, plan domain.PlanSnapshot) (domain.Risk, error) {
	pol, _, err := s.policy(ctx, projectID)
	if err != nil {
		return "", err
	}
	return pol.Evaluate(plan.Risk, plan.Targets()).Risk, nil
}

// PlanEvent is the workflow's "plan revision accepted" event.
type PlanEvent struct {
	TaskID    string
	ProjectID string
	TaskTitle string
	Revision  int
	PlanHash  string
	Risk      domain.Risk // effective risk stored with the revision
	Plan      domain.PlanSnapshot
}

func (s *Service) record(ctx context.Context, actor auditapp.Actor, kind string, a domain.Approval, extra map[string]string) error {
	d := map[string]string{"taskId": a.TaskID, "planRevision": strconv.Itoa(a.Revision), "planHash": a.PlanHash,
		"scope": string(a.Scope), "risk": string(a.Risk)}
	if a.StepKey != "" {
		d["stepKey"] = a.StepKey
	}
	for k, v := range extra {
		d[k] = v
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: actor, Kind: kind, ProjectID: a.ProjectID,
		Subject: "approval:" + a.ID, Details: d})
}

// notify enqueues the Owner notification for a new pending approval (ids only: the handler loads the rest).
func (s *Service) notify(ctx context.Context, a domain.Approval) error {
	payload, err := json.Marshal(map[string]any{"approvalId": a.ID, "projectId": a.ProjectID, "taskId": a.TaskID,
		"planRevision": a.Revision, "scope": a.Scope, "reason": a.Reason, "risk": a.Risk})
	if err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegram, Topic: TopicApprovalRequested,
		Key: "approval/" + a.ID + "/requested", Payload: payload}); err != nil {
		return fmt.Errorf("enqueueing approval notification: %w", err)
	}
	return nil
}

// auditPaths bounds the paths named in one audit entry.
const auditPaths = 20

// pathSummary lists the first auditPaths paths and counts the rest.
func pathSummary(paths []string) string {
	if len(paths) <= auditPaths {
		return strings.Join(paths, ", ")
	}
	return strings.Join(paths[:auditPaths], ", ") + fmt.Sprintf(" (+%d more)", len(paths)-auditPaths)
}

func (s *Service) request(ctx context.Context, r domain.Request, now time.Time, notify bool) error {
	a, err := domain.NewRequest(r, now)
	if err != nil {
		return err
	}
	if err := s.Repo.Create(ctx, a); err != nil {
		return fmt.Errorf("creating approval: %w", err)
	}
	extra := map[string]string{"reason": string(a.Reason)}
	if len(a.Paths) > 0 { // the diff summary of a scope_exceeded request (KIN-51)
		extra["paths"] = pathSummary(a.Paths)
	}
	if err := s.record(ctx, auditapp.System(), KindRequested, a, extra); err != nil {
		return err
	}
	if notify {
		return s.notify(ctx, a)
	}
	return nil
}

// supersede retires the task's pending approvals that keep(a) selects.
func (s *Service) supersede(ctx context.Context, taskID string, now time.Time, keep func(domain.Approval) bool) error {
	return s.supersedeWith(ctx, taskID, now, nil, keep)
}

// supersedeWith is supersede with more details for the audit entries (why).
func (s *Service) supersedeWith(ctx context.Context, taskID string, now time.Time, why map[string]string,
	keep func(domain.Approval) bool) error {
	all, err := s.Repo.ForTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("loading approvals: %w", err)
	}
	for _, a := range all {
		if a.State != domain.StatePending || !keep(a) {
			continue
		}
		a.Supersede(now)
		if err := s.Repo.Save(ctx, a); err != nil {
			return fmt.Errorf("superseding approval %s: %w", a.ID, err)
		}
		if err := s.record(ctx, auditapp.System(), KindSuperseded, a, why); err != nil {
			return err
		}
	}
	return nil
}

// PlanAccepted runs in the workflow's transaction when a plan revision becomes current: pending approvals of older
// revisions are superseded; an L2/L3 revision gets a pending execute approval (the Owner is notified) and a
// separate pending integrate_dev request, each only as far as the project's autonomy does not answer it (KIN-291);
// an L0/L1 revision gets integrate_dev granted by the policy. A task the Owner wants to be asked about gets both
// requests whatever its risk.
func (s *Service) PlanAccepted(ctx context.Context, ev PlanEvent) error {
	now := s.now()
	if err := s.supersede(ctx, ev.TaskID, now, func(a domain.Approval) bool { return a.Revision < ev.Revision }); err != nil {
		return err
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	if err != nil {
		return err
	}
	if !st.ownerStarts(ev.Risk) && !st.ownerMerges(ev.Risk) {
		if ev.Risk.RequiresApproval() {
			return nil // decided when it starts and merges, by the autonomy in force then
		}
		base, err := s.planRequest(ctx, ev, domain.ScopeIntegrateDev)
		if err != nil {
			return err
		}
		a, err := domain.GrantByPolicy(base, now)
		if err != nil {
			return err
		}
		if err := s.Repo.Create(ctx, a); err != nil {
			return fmt.Errorf("creating approval: %w", err)
		}
		return s.record(ctx, auditapp.System(), KindGrantedByPolicy, a, nil)
	}
	if st.ownerStarts(ev.Risk) {
		if err := s.requestPlan(ctx, ev, domain.ScopeExecute, now, true); err != nil {
			return err
		}
	}
	if st.ownerMerges(ev.Risk) {
		// actionable only after verification (TaskVerifying notifies then)
		return s.requestPlan(ctx, ev, domain.ScopeIntegrateDev, now, false)
	}
	return nil
}

// planRequest is a request of scope for the plan revision, with the policy's findings. A merge request carries the
// effective risk of what was really changed and the findings of those files (KIN-514).
func (s *Service) planRequest(ctx context.Context, ev PlanEvent, scope domain.Scope) (domain.Request, error) {
	pol, _, err := s.policy(ctx, ev.ProjectID)
	if err != nil {
		return domain.Request{}, err
	}
	risk, findings := ev.Risk, pol.Evaluate(ev.Plan.Risk, ev.Plan.Targets()).Findings
	if scope == domain.ScopeIntegrateDev {
		st, err := s.mergeRisk(ctx, ev)
		if err != nil {
			return domain.Request{}, err
		}
		risk, findings = st.Risk, append(findings, st.Findings...)
	}
	return domain.Request{ID: s.NewID(), ProjectID: ev.ProjectID, TaskID: ev.TaskID, TaskTitle: ev.TaskTitle,
		Revision: ev.Revision, PlanHash: ev.PlanHash, Scope: scope, Reason: domain.ReasonPlan, Risk: risk,
		ProposedRisk: ev.Plan.Risk, Findings: findings}, nil
}

// changesNotChecked is the finding for files the policy could not be applied to: the real diff is unknown.
const changesNotChecked = "(changed files not fully reported)"

// maxHiddenFindings bounds the disguised paths a merge request names; one is enough to raise it to L3.
const maxHiddenFindings = 20

// mergeState is what the merge into dev is judged by.
type mergeState struct {
	Risk     domain.Risk
	Findings []domain.Finding // of the files really changed
	// Fingerprint identifies the changes (head commits and changed files): an approval is for the changes it reviewed.
	Fingerprint string
}

// fingerprint is a stable digest of the changes the agents made so far.
func fingerprint(changed []ChangedFiles) string {
	type entry struct{ repo, head, files string }
	es := make([]entry, 0, len(changed))
	for _, c := range changed {
		files := slices.Clone(c.Files)
		slices.Sort(files)
		es = append(es, entry{c.Repository, c.Head, fmt.Sprintf("%t\x01%s", c.Truncated, strings.Join(files, "\x01"))})
	}
	slices.SortFunc(es, func(a, b entry) int { // not the order the steps happen to be in
		return strings.Compare(a.repo+"\x00"+a.head+"\x00"+a.files, b.repo+"\x00"+b.head+"\x00"+b.files)
	})
	h := sha256.New()
	h.Write([]byte("kindevai-changes-v1"))
	for _, e := range es {
		fmt.Fprintf(h, "\x00%s\x00%s\x00%s", e.repo, e.head, e.files)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// mergeRisk is the risk the merge into dev is judged by: the plan's approved risk raised by the project's policy
// applied to the files the agents really changed, in or out of the plan's scope (KIN-514: a file beyond the scope
// no longer stops the step, so the merge is where it is looked at). Files that cannot be checked (a truncated
// report, an invalid path) count as L2, a path that could read as another one as L3 (KIN-620). The findings name the sensitive paths. Paths match case-insensitively.
func (s *Service) mergeRisk(ctx context.Context, ev PlanEvent) (mergeState, error) {
	changed, err := s.Workflow.ChangedFiles(ctx, ev.TaskID, ev.Revision)
	if err != nil {
		return mergeState{}, err
	}
	st := mergeState{Risk: ev.Risk, Fingerprint: fingerprint(changed)}
	if len(changed) == 0 {
		return st, nil
	}
	pol, _, err := s.policy(ctx, ev.ProjectID)
	if err != nil {
		return mergeState{}, err
	}
	var targets []domain.Target
	var hidden []domain.Finding
	unchecked := false
	for _, c := range changed {
		unchecked = unchecked || c.Truncated
		for _, f := range c.Files {
			if domain.Disguised(f) {
				hidden = append(hidden, domain.HiddenFinding(c.Repository, f))
				continue
			}
			if !domain.ValidChangedPath(f) {
				unchecked = true
				continue
			}
			targets = append(targets, domain.Target{Repository: c.Repository, Path: path.Clean(f)})
		}
	}
	a := pol.Evaluate(ev.Risk, targets)
	st.Risk, st.Findings = a.Risk, a.Findings
	if unchecked {
		if !st.Risk.AtLeast(domain.RiskL2) {
			st.Risk = domain.RiskL2
		}
		st.Findings = append(st.Findings, domain.Finding{Category: domain.CategoryPaths, Risk: domain.RiskL2, Path: changesNotChecked})
	}
	if len(hidden) > 0 {
		slices.SortFunc(hidden, func(a, b domain.Finding) int {
			return strings.Compare(a.Repository+"\x00"+a.Path, b.Repository+"\x00"+b.Path)
		})
		hidden = slices.Compact(hidden)
		st.Risk, st.Findings = domain.RiskL3, append(st.Findings, hidden[:min(len(hidden), maxHiddenFindings)]...)
	}
	return st, nil
}

// refreshPending brings a pending merge request up to date with the changes of a new round: the Owner reads the
// risk and sensitive paths of what is to be merged now.
func (s *Service) refreshPending(ctx context.Context, a domain.Approval, ev PlanEvent) error {
	if a.State != domain.StatePending || a.Scope != domain.ScopeIntegrateDev || a.Reason != domain.ReasonPlan {
		return nil
	}
	st, err := s.mergeRisk(ctx, ev)
	if err != nil {
		return err
	}
	pol, _, err := s.policy(ctx, ev.ProjectID)
	if err != nil {
		return err
	}
	findings := append(pol.Evaluate(ev.Plan.Risk, ev.Plan.Targets()).Findings, st.Findings...)
	if findings == nil {
		findings = []domain.Finding{}
	}
	if a.Risk == st.Risk && slices.Equal(a.Findings, findings) {
		return nil
	}
	a.Risk, a.Findings = st.Risk, findings
	return s.Repo.Refresh(ctx, a)
}

func (s *Service) requestPlan(ctx context.Context, ev PlanEvent, scope domain.Scope, now time.Time, notify bool) error {
	r, err := s.planRequest(ctx, ev, scope)
	if err != nil {
		return err
	}
	return s.request(ctx, r, now, notify)
}

// TaskVerifying runs in the workflow's transaction when a task enters VERIFYING on plan revision rev (KIN-106): its integrate_dev approval is now actionable, so the Owner is notified (once per approval: the
// notification's outbox key is the approval's). A merge the Owner has to approve since the plan was accepted (the
// autonomy was tightened, KIN-291) is requested here.
func (s *Service) TaskVerifying(ctx context.Context, taskID string, rev int) error {
	ev, err := s.currentPlan(ctx, taskID)
	if err != nil || ev.Revision != rev {
		return err
	}
	all, err := s.Repo.ForTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("loading approvals: %w", err)
	}
	for _, a := range all {
		if a.Scope != domain.ScopeIntegrateDev || a.State != domain.StatePending || a.Revision != ev.Revision {
			continue
		}
		if a.Reason == domain.ReasonConflictResolved { // KIN-389: told, but it is no answer about the plan's merge
			if err := s.notify(ctx, a); err != nil {
				return err
			}
			continue
		}
		if err := s.refreshPending(ctx, a, ev); err != nil {
			return err
		}
		return s.notify(ctx, a)
	}
	ms, err := s.mergeRisk(ctx, ev)
	if err != nil {
		return err
	}
	if ownerAnswer(all, ev, domain.ScopeIntegrateDev, ms.Fingerprint) != "" {
		return nil
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	if err != nil || !st.ownerMerges(ms.Risk) {
		return err
	}
	return s.requestPlan(ctx, ev, domain.ScopeIntegrateDev, s.now(), true)
}

// TaskClosed runs in the workflow's transaction when a task is cancelled or failed: its pending approvals are moot.
func (s *Service) TaskClosed(ctx context.Context, taskID string) error {
	return s.supersede(ctx, taskID, s.now(), func(domain.Approval) bool { return true })
}

// ReasonMergedOnGitHub is the reason code of the approvals that MergedOnGitHub closed.
const ReasonMergedOnGitHub = "merged_on_github"

// MergedOnGitHub runs in the workflow's transaction when somebody merged a pull request of the task on GitHub (KIN-611):
// the pending approvals that asked about it are moot. They are closed as not needed any more with that reason, never as
// approved: those of the step, or with done (everything is merged) all of the task.
func (s *Service) MergedOnGitHub(ctx context.Context, taskID, stepID string, done bool) error {
	return s.supersedeWith(ctx, taskID, s.now(), map[string]string{"reasonCode": ReasonMergedOnGitHub,
		"reason": "the pull request was merged on GitHub"}, func(a domain.Approval) bool {
		return done || a.StepID != "" && a.StepID == stepID
	})
}

// StepChanges is a runner's report of the files a step changed (from the authenticated runner channel).
// Unreported counts changed files the report does not list (truncated or unreadable, KIN-51): they cannot be
// checked, so any stops the step.
type StepChanges struct {
	StepID     string
	RunnerID   string
	Fence      int64
	Changed    []string
	Unreported int
	// Missing: the attempt worked in a worktree and ended without a final report (KIN-78); what it changed is
	// unknown, so the step stops like on a truncated report.
	Missing bool
}

// MissingChangesReport stands for the files of an attempt that sent no final changes report (KIN-78) in a
// scope_exceeded request, like "(+N unreported)" for a truncated one.
const MissingChangesReport = "(changes report not received)"

// MaxChangedFiles bounds the files one report is checked against; a longer report stops the step anyway.
const MaxChangedFiles = 2000

// CheckChanges compares a step's changed files with its plan scope and the revision's approved risk and returns the
// violation. KIN-514: files beyond the scope are information for the diff summary and review card, never a stop: the
// step is not held and nothing is asked of the Owner (the final merge gate and the independent review cover it).
// Only an attempt that ended without any final changes report (KIN-78) still stops the step in one transaction,
// with a scope_exceeded request, since what it changed is unknown and nothing can be published. Stored
// scope_exceeded approvals of older revisions stay readable and decidable.
func (s *Service) CheckChanges(ctx context.Context, ch StepChanges) (domain.Violation, error) {
	var v domain.Violation
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		st, err := s.Workflow.Step(ctx, ch.StepID)
		if err != nil {
			return err
		}
		t, err := s.Workflow.Task(ctx, st.TaskID)
		if err != nil {
			return err
		}
		pol, _, err := s.policy(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		changed := ch.Changed
		more := max(ch.Unreported, 0)
		if len(changed) > MaxChangedFiles {
			more += len(changed) - MaxChangedFiles
			changed = changed[:MaxChangedFiles]
		}
		v = domain.CheckChanges(st.Scope, st.Risk, pol, st.Repository, changed)
		if more > 0 {
			v.Outside = append(v.Outside, fmt.Sprintf("(+%d unreported)", more))
		}
		if !ch.Missing {
			return nil
		}
		v.Outside = append(v.Outside, MissingChangesReport)
		if err := s.Workflow.HoldStep(ctx, ch.StepID, ch.RunnerID, ch.Fence, "no changes report from the attempt"); err != nil {
			return err
		}
		return s.request(ctx, domain.Request{ID: s.NewID(), ProjectID: t.ProjectID, TaskID: t.ID, TaskTitle: t.Title,
			Revision: st.Revision, PlanHash: st.PlanHash, Scope: domain.ScopeExecute, Reason: domain.ReasonScopeExceeded,
			StepKey: st.Key, StepID: st.StepID, Paths: []string{MissingChangesReport}, Risk: st.Risk}, s.now(), true)
	})
	return v, err
}

// visible returns the projects whose approvals p may see: every project for the Owner, the projects p
// administers otherwise (Members do not see approvals).
func (s *Service) visible(ctx context.Context, p auth.Principal) (map[string]ProjectRef, error) {
	ps, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProjectRef, len(ps))
	for _, pr := range ps {
		if p.Owner || pr.Role == RoleProjectAdmin {
			out[pr.ID] = pr
		}
	}
	return out, nil
}

// ListQuery filters the Approval Center list.
type ListQuery struct {
	States []domain.State
	TaskID string // one task's approvals (KIN-25); empty = all
}

// ListItem is an approval with its project's name.
type ListItem struct {
	domain.Approval
	ProjectName string
	Member      string // the login of the member who started the task (KIN-384), "" for others' tasks
}

// MaxList bounds one list response.
const MaxList = 200

// List returns the approvals p may see, newest first.
func (s *Service) List(ctx context.Context, p auth.Principal, q ListQuery) ([]ListItem, error) {
	vis, err := s.visible(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(vis) == 0 {
		return []ListItem{}, nil
	}
	f := Filter{AllProjects: p.Owner, States: q.States, TaskID: q.TaskID, Limit: MaxList}
	for id := range vis {
		f.ProjectIDs = append(f.ProjectIDs, id)
	}
	slices.Sort(f.ProjectIDs)
	as, err := s.Repo.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("listing approvals: %w", err)
	}
	members := map[string]domain.Hold{}
	if s.Autonomy != nil {
		ids := make([]string, 0, len(as))
		for _, a := range as {
			ids = append(ids, a.TaskID)
		}
		if members, err = s.Autonomy.MemberTasks(ctx, ids); err != nil {
			return nil, fmt.Errorf("loading who started the tasks: %w", err)
		}
	}
	out := make([]ListItem, 0, len(as))
	for _, a := range as {
		out = append(out, ListItem{Approval: a, ProjectName: vis[a.ProjectID].Name, Member: members[a.TaskID].By})
	}
	return out, nil
}

// PendingIn lists every pending approval of the projects, oldest first. Trusted: the blockers read model (KIN-244)
// checked that its caller sees the projects.
func (s *Service) PendingIn(ctx context.Context, projectIDs []string) ([]domain.Approval, error) {
	return s.Repo.PendingIn(ctx, projectIDs)
}

// Detail is one approval in the Approval Center: the task, the revision it binds to, the previous revision and
// what changed, and the task's other approvals.
type Detail struct {
	Approval    domain.Approval
	ProjectName string
	Task        TaskRef
	Revision    RevisionRef
	Previous    *RevisionRef
	Changes     []domain.Change
	Related     []domain.Approval
	CanDecide   bool
	Member      string // the login of the member who started the task (KIN-384), "" for others' tasks
	// Fingerprint identifies the changes of a pending merge request as shown now (KIN-516): approving sends it back as
	// DecideInput.Reviewed, so a diff that moved since is refused as stale. "" for other requests.
	Fingerprint string
}

// Get returns an approval p may see (domain.ErrNotFound otherwise).
func (s *Service) Get(ctx context.Context, p auth.Principal, id string) (Detail, error) {
	vis, err := s.visible(ctx, p)
	if err != nil {
		return Detail{}, err
	}
	a, err := s.Repo.Get(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	pr, ok := vis[a.ProjectID]
	if !ok {
		return Detail{}, domain.ErrNotFound
	}
	t, err := s.Workflow.Task(ctx, a.TaskID)
	if err != nil {
		return Detail{}, err
	}
	rev, err := s.Workflow.Revision(ctx, a.TaskID, a.Revision)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Approval: a, ProjectName: pr.Name, Task: t, Revision: rev,
		CanDecide: domain.CanDecide(p.Owner) && a.State == domain.StatePending}
	if a.Revision > 1 {
		prev, err := s.Workflow.Revision(ctx, a.TaskID, a.Revision-1)
		if err != nil {
			return Detail{}, err
		}
		d.Previous = &prev
		d.Changes = domain.DiffPlans(prev.Plan, rev.Plan)
	}
	if d.Related, err = s.Repo.ForTask(ctx, a.TaskID); err != nil {
		return Detail{}, err
	}
	if a.Scope == domain.ScopeIntegrateDev && a.Reason == domain.ReasonPlan && a.State == domain.StatePending {
		changed, err := s.Workflow.ChangedFiles(ctx, a.TaskID, a.Revision)
		if err != nil {
			return Detail{}, err
		}
		d.Fingerprint = fingerprint(changed)
	}
	if s.Autonomy != nil {
		m, err := s.Autonomy.MemberTask(ctx, a.TaskID)
		if err != nil {
			return Detail{}, err
		}
		if m != nil {
			d.Member = m.By
		}
	}
	return d, nil
}

// RevisionDiff is one plan revision of a task with the revision it is compared with (the previous one by
// default; nil for revision 1) and what changed (KIN-97).
type RevisionDiff struct {
	Task     TaskRef
	Revision RevisionRef
	Previous *RevisionRef
	Changes  []domain.Change
}

// RevisionDiff returns revision n of a task p may see, compared with revision base (0 = n-1). Unlike approvals,
// every role that sees the task sees its revisions, like the task page. A task outside p's projects, or a missing
// revision, is domain.ErrNotFound; base == n is a validation error.
func (s *Service) RevisionDiff(ctx context.Context, p auth.Principal, taskID string, n, base int) (RevisionDiff, error) {
	if n < 1 {
		return RevisionDiff{}, domain.ErrNotFound
	}
	if base == n || base < 0 {
		return RevisionDiff{}, &domain.ValidationError{Field: "base", Code: "base_invalid"}
	}
	ps, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return RevisionDiff{}, err
	}
	t, err := s.Workflow.Task(ctx, taskID)
	if err != nil {
		return RevisionDiff{}, err
	}
	if !slices.ContainsFunc(ps, func(pr ProjectRef) bool { return pr.ID == t.ProjectID }) {
		return RevisionDiff{}, domain.ErrNotFound
	}
	rev, err := s.Workflow.Revision(ctx, taskID, n)
	if err != nil {
		return RevisionDiff{}, err
	}
	d := RevisionDiff{Task: t, Revision: rev}
	if base == 0 {
		base = n - 1
	}
	if base < 1 {
		return d, nil
	}
	prev, err := s.Workflow.Revision(ctx, taskID, base)
	if err != nil {
		return RevisionDiff{}, err
	}
	d.Previous = &prev
	d.Changes = domain.DiffPlans(prev.Plan, rev.Plan)
	return d, nil
}

// DecideInput is the Owner's decision on the revision and hash they reviewed.
type DecideInput struct {
	Approve  bool
	Revision int
	PlanHash string
	Comment  string
	// Reviewed is the fingerprint of the changes the Owner looked at (KIN-516 will send it): when set and the changes
	// are different now, an approval of the merge is refused as stale. Empty: the changes as they are at the click.
	Reviewed string
}

// Decide approves or rejects an approval (Owner only). The decision and its effect on the workflow commit
// together: execute approves/rejects the plan revision in the workflow (stale -> domain.ErrStaleRevision, nothing
// is approved); integrate_dev needs the task VERIFYING on that revision; scope_exceeded resumes the held step or,
// rejected, cancels the task.
// CheckDecide validates the Owner's decision without saving it, so a handler can refuse a stale or invalid one before
// asking for a step-up; needsStepUp tells whether the decision needs one (approving at L2/L3, KIN-441).
func (s *Service) CheckDecide(ctx context.Context, p auth.Principal, id string, in DecideInput) (a domain.Approval, needsStepUp bool, err error) {
	if !domain.CanDecide(p.Owner) {
		return domain.Approval{}, false, domain.ErrForbidden
	}
	if a, err = s.Repo.Get(ctx, id); err != nil {
		return domain.Approval{}, false, err
	}
	trial := a
	if err := trial.Decide(domain.Decision{Approver: domain.Approver{ID: p.UserID, Login: p.Login}, Approve: in.Approve,
		Revision: in.Revision, PlanHash: in.PlanHash, Comment: in.Comment}, s.now()); err != nil {
		return domain.Approval{}, false, err
	}
	// KIN-618: a plan that cannot be approved is refused before the step-up is asked for.
	if in.Approve && a.Scope == domain.ScopeExecute && a.Reason != domain.ReasonScopeExceeded {
		rev, err := s.Workflow.Revision(ctx, a.TaskID, a.Revision)
		if err != nil {
			return domain.Approval{}, false, err
		}
		if rev.HiddenText {
			return domain.Approval{}, false, domain.ErrHiddenText
		}
	}
	return a, a.NeedsStepUp(in.Approve), nil
}

func (s *Service) Decide(ctx context.Context, p auth.Principal, id string, in DecideInput) (domain.Approval, error) {
	if !domain.CanDecide(p.Owner) {
		return domain.Approval{}, domain.ErrForbidden
	}
	var a domain.Approval
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if a, err = s.Repo.Get(ctx, id); err != nil {
			return err
		}
		if err := a.Decide(domain.Decision{Approver: domain.Approver{ID: p.UserID, Login: p.Login}, Approve: in.Approve,
			Revision: in.Revision, PlanHash: in.PlanHash, Comment: in.Comment}, s.now()); err != nil {
			return err
		}
		if in.Approve && a.Scope == domain.ScopeIntegrateDev && a.Reason == domain.ReasonPlan {
			// The approval is for the changes as they are now (KIN-514); a later round makes it stale.
			changed, err := s.Workflow.ChangedFiles(ctx, a.TaskID, a.Revision)
			if err != nil {
				return err
			}
			a.Reviewed = fingerprint(changed)
			if in.Reviewed != "" && in.Reviewed != a.Reviewed {
				return domain.ErrStaleRevision
			}
		}
		if err := s.Repo.Save(ctx, a); err != nil {
			return err
		}
		if err := s.apply(ctx, a, in.Approve); err != nil {
			return err
		}
		kind := KindRejected
		if in.Approve {
			kind = KindApproved
		}
		return s.record(ctx, auditapp.UserActor(p), kind, a, map[string]string{"reason": string(a.Reason),
			"comment": a.Comment})
	})
	if err != nil {
		return domain.Approval{}, err
	}
	return a, nil
}

// apply carries a decision over to the workflow.
func (s *Service) apply(ctx context.Context, a domain.Approval, approve bool) error {
	switch {
	case a.Reason == domain.ReasonScopeExceeded:
		// The held step belongs to the running execution of this revision; anything else is stale.
		t, err := s.Workflow.Task(ctx, a.TaskID)
		if err != nil {
			return err
		}
		if t.PlanRevision != a.Revision {
			return domain.ErrStaleRevision
		}
		if t.State != TaskRunning {
			return domain.ErrNotReady
		}
		if approve {
			return s.Workflow.ResumeStep(ctx, a.StepID)
		}
		return s.Workflow.CancelTask(ctx, a.TaskID, "scope extension rejected: "+a.Comment)
	case a.Scope == domain.ScopeExecute:
		if approve {
			return s.Workflow.ApprovePlan(ctx, a.TaskID, a.Revision, a.PlanHash)
		}
		if err := s.Workflow.RejectPlan(ctx, a.TaskID, a.Revision, a.PlanHash); err != nil {
			return err
		}
		// The rejected revision will never run: its merge-into-dev request is moot.
		return s.supersede(ctx, a.TaskID, s.now(), func(o domain.Approval) bool {
			return o.Revision == a.Revision && o.Scope == domain.ScopeIntegrateDev
		})
	default: // integrate_dev: the merge gate (KIN-37) reads the decision; the task must be verified on this revision
		t, err := s.Workflow.Task(ctx, a.TaskID)
		if err != nil {
			return err
		}
		if t.PlanRevision != a.Revision {
			return domain.ErrStaleRevision
		}
		if approve && t.State != TaskVerifying {
			return domain.ErrNotReady
		}
		return nil
	}
}

// PolicyView is a project's risk policy; Custom is false while the default applies. SetPolicy takes the Version back.
type PolicyView struct {
	Policy  domain.Policy
	Custom  bool
	Version string
}

func policyView(p domain.Policy, custom bool) PolicyView {
	return PolicyView{Policy: p, Custom: custom, Version: p.Version(custom)}
}

func (s *Service) project(ctx context.Context, p auth.Principal, projectID string) (ProjectRef, error) {
	ps, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return ProjectRef{}, err
	}
	i := slices.IndexFunc(ps, func(pr ProjectRef) bool { return pr.ID == projectID })
	if i < 0 {
		return ProjectRef{}, domain.ErrNotFound
	}
	return ps[i], nil
}

// Policy returns the project's risk policy (Owner and the project's admins).
func (s *Service) Policy(ctx context.Context, p auth.Principal, projectID string) (PolicyView, error) {
	pr, err := s.project(ctx, p, projectID)
	if err != nil {
		return PolicyView{}, err
	}
	if !p.Owner && pr.Role != RoleProjectAdmin {
		return PolicyView{}, domain.ErrForbidden
	}
	pol, custom, err := s.policy(ctx, projectID)
	if err != nil {
		return PolicyView{}, err
	}
	return policyView(pol, custom), nil
}

// CheckSetPolicy refuses a risk policy change before a step-up (KIN-441) for the same reasons SetPolicy would: not
// the Owner, an unknown project, a policy changed since version was read, invalid rules.
func (s *Service) CheckSetPolicy(ctx context.Context, p auth.Principal, projectID, version string, rules []domain.Rule) error {
	_, _, err := s.checkPolicy(ctx, p, projectID, version, rules)
	return err
}

// checkPolicy returns the policy in force and the one that would replace it.
func (s *Service) checkPolicy(ctx context.Context, p auth.Principal, projectID, version string, rules []domain.Rule) (prev, next domain.Policy, err error) {
	prev, _, err = s.readForChange(ctx, p, projectID, version)
	if err != nil {
		return prev, next, err
	}
	next, err = prev.Revise(rules)
	return prev, next, err
}

// readForChange is the policy in force for a change of it: by the Owner, of a project they see, based on version.
func (s *Service) readForChange(ctx context.Context, p auth.Principal, projectID, version string) (domain.Policy, bool, error) {
	var none domain.Policy
	if !p.Owner {
		return none, false, domain.ErrForbidden
	}
	if _, err := s.project(ctx, p, projectID); err != nil {
		return none, false, err
	}
	if version == "" {
		return none, false, &domain.ValidationError{Field: "version", Code: "required"}
	}
	pol, custom, err := s.policy(ctx, projectID)
	if err != nil {
		return none, false, err
	}
	if pol.Version(custom) != version {
		return none, false, domain.ErrPolicyChanged
	}
	return pol, custom, nil
}

// CheckResetPolicy refuses a reset before a step-up for the same reasons ResetPolicy would.
func (s *Service) CheckResetPolicy(ctx context.Context, p auth.Principal, projectID, version, defaultsVersion string) error {
	_, _, err := s.readForReset(ctx, p, projectID, version, defaultsVersion)
	return err
}

// readForReset is readForChange, and the caller saw the defaults the reset brings: an upgrade may have changed them since.
func (s *Service) readForReset(ctx context.Context, p auth.Principal, projectID, version, defaultsVersion string) (domain.Policy, bool, error) {
	pol, custom, err := s.readForChange(ctx, p, projectID, version)
	switch {
	case err != nil:
	case defaultsVersion == "":
		err = &domain.ValidationError{Field: "defaultsVersion", Code: "required"}
	case defaultsVersion != domain.DefaultPolicy().Version(false):
		err = domain.ErrPolicyChanged
	}
	return pol, custom, err
}

// ResetPolicy drops the project's own rules, so it follows DefaultPolicy again, also as that changes (KIN-597). Same
// right and version check as SetPolicy. The reset itself touches no approval; as after a save, refreshPending rates a waiting
// merge request by the rules then in force at the next look at its merge.
func (s *Service) ResetPolicy(ctx context.Context, p auth.Principal, projectID, version, defaultsVersion string) (PolicyView, error) {
	next := domain.DefaultPolicy()
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		prev, custom, err := s.readForReset(ctx, p, projectID, version, defaultsVersion)
		if err != nil || !custom {
			return err
		}
		if err := s.Repo.DeletePolicy(ctx, projectID); err != nil {
			return fmt.Errorf("resetting risk policy: %w", err)
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindPolicyReset,
			ProjectID: projectID, Subject: "project:" + projectID, Details: policyChange(prev, next)})
	})
	if err != nil {
		return PolicyView{}, err
	}
	return policyView(next, false), nil
}

// SetPolicy replaces the project's risk policy the caller read as version (Owner only, KIN-A-21). The version is compared
// in the transaction that saves: of two dialogs opened on the same rules only the first one wins (KIN-593).
func (s *Service) SetPolicy(ctx context.Context, p auth.Principal, projectID, version string, rules []domain.Rule) (PolicyView, error) {
	var next domain.Policy
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var prev domain.Policy
		var err error
		if prev, next, err = s.checkPolicy(ctx, p, projectID, version, rules); err != nil {
			return err
		}
		if err := s.Repo.SavePolicy(ctx, projectID, next, p.UserID, s.now()); err != nil {
			return fmt.Errorf("saving risk policy: %w", err)
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindPolicyUpdated,
			ProjectID: projectID, Subject: "project:" + projectID, Details: policyChange(prev, next)})
	})
	if err != nil {
		return PolicyView{}, err
	}
	return policyView(next, true), nil
}

// policyChange is what the audit log keeps of a saved policy: each category's level and number of paths, and which paths
// went and came (KIN-593). "dropped" sorts before "new" on the audit page: what is no longer watched matters most.
func policyChange(prev, next domain.Policy) map[string]string {
	d := map[string]string{}
	for _, r := range next.Rules {
		c, old := string(r.Category), prev.Rule(r.Category).Patterns
		d[c] = fmt.Sprintf("%s:%d", r.Risk, len(r.Patterns))
		if gone := without(old, r.Patterns); len(gone) > 0 {
			d[c+"_paths_dropped"] = auditapp.ListValue(gone)
		}
		if added := without(r.Patterns, old); len(added) > 0 {
			d[c+"_paths_new"] = auditapp.ListValue(added)
		}
	}
	return d
}

// without lists the items of a that are not in b.
func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(x string) bool { return slices.Contains(b, x) })
}
