package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Scope is the boundary an approval opens (KIN-A-12 "Три независимые границы"). Release into main/master is
// always manual and outside the platform, so there is no scope for it.
type Scope string

const (
	ScopeExecute      Scope = "execute"       // develop the task by this plan revision
	ScopeIntegrateDev Scope = "integrate_dev" // merge/push the verified result into dev
)

// Valid reports a known scope.
func (s Scope) Valid() bool { return s == ScopeExecute || s == ScopeIntegrateDev }

// Reason says why an approval was requested.
type Reason string

const (
	ReasonPlan          Reason = "plan"           // a plan revision at L2/L3, or integrate_dev of one
	ReasonScopeExceeded Reason = "scope_exceeded" // a running step changed files beyond its approved scope
	// ReasonConflictResolved: the agent resolved a merge conflict of a step with the integration branch (KIN-389); the
	// resolution is new code, so its merge into dev waits for the Owner where the task's autonomy does not cover it.
	ReasonConflictResolved Reason = "conflict_resolved"
)

// Resolution is what the Owner is shown about a conflict resolution (KIN-389): in plain words, never the code.
// Summary is the agent's own account (untrusted text, shown as text only); Tests the runner's test evidence
// (passed, failed, missing, not_configured); Reviewed that the independent review approved it; Beyond that a person
// let the agent resolve a conflict beyond its limits.
type Resolution struct {
	Repository string
	Round      int
	Summary    string
	Tests      string
	Reviewed   bool
	Beyond     bool
}

// MaxResolutionSummary bounds Resolution.Summary (runes).
const MaxResolutionSummary = 600

// State is an approval's lifecycle: pending until the Owner decides; superseded when a newer plan revision or
// the task's end makes it moot. Decided and superseded approvals never change again.
type State string

const (
	StatePending    State = "pending"
	StateApproved   State = "approved"
	StateRejected   State = "rejected"
	StateSuperseded State = "superseded"
)

// Valid reports a known state.
func (s State) Valid() bool {
	return s == StatePending || s == StateApproved || s == StateRejected || s == StateSuperseded
}

// PolicyApprover is the approver label of an approval granted by the policy (L0/L1 integrate_dev).
const PolicyApprover = "policy"

// Limits.
const (
	MaxCommentLen = 2000
	maxPaths      = 500
)

var planHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Request is the input for a new approval.
type Request struct {
	ID           string
	ProjectID    string
	TaskID       string
	TaskTitle    string // snapshot for the Approval Center list
	Revision     int
	PlanHash     string
	Scope        Scope
	Reason       Reason
	StepKey      string   // the step that exceeded its scope (ReasonScopeExceeded)
	StepID       string   // its execution step, resumed on approval
	Paths        []string // the files beyond the scope; approving adds them to the step's scope
	Risk         Risk     // effective risk of the revision
	ProposedRisk Risk     // what the planner proposed
	Findings     []Finding
	Resolution   *Resolution // ReasonConflictResolved: what was resolved and how (Paths: the conflicted files)
}

// Approval binds a decision to one task, plan revision and planHash, scope and risk (KIN-A-14 "Approval").
type Approval struct {
	ID           string
	ProjectID    string
	TaskID       string
	TaskTitle    string
	Revision     int
	PlanHash     string
	Scope        Scope
	Reason       Reason
	StepKey      string
	StepID       string
	Paths        []string
	Risk         Risk
	ProposedRisk Risk
	Findings     []Finding
	Resolution   *Resolution
	// Reviewed binds an approved integrate_dev decision to the changes the Owner reviewed (KIN-514): a fingerprint of
	// the head commits and changed files at the decision. "" for approvals made before it existed.
	Reviewed    string
	State       State
	ApproverID  string // user id; "" for the policy
	Approver    string // login at decision time, or PolicyApprover
	Comment     string
	RequestedAt time.Time
	DecidedAt   *time.Time
}

// NewRequest validates r and returns a pending approval.
func NewRequest(r Request, now time.Time) (Approval, error) {
	switch {
	case r.ID == "" || r.ProjectID == "" || r.TaskID == "":
		return Approval{}, invalid("taskId", "task_required")
	case r.Revision < 1:
		return Approval{}, invalid("planRevision", "revision_number")
	case !planHashRe.MatchString(r.PlanHash):
		return Approval{}, invalid("planHash", "hash_format")
	case !r.Scope.Valid():
		return Approval{}, invalid("scope", "scope_unknown")
	case !r.Risk.Valid() || (r.ProposedRisk != "" && !r.ProposedRisk.Valid()):
		return Approval{}, invalid("risk", "risk_level")
	case r.Reason != ReasonPlan && r.Reason != ReasonScopeExceeded && r.Reason != ReasonConflictResolved:
		return Approval{}, invalid("reason", "reason_unknown")
	case r.Reason == ReasonScopeExceeded && (r.StepKey == "" || r.StepID == "" || r.Scope != ScopeExecute):
		return Approval{}, invalid("stepKey", "step_required")
	case r.Reason == ReasonConflictResolved && (r.StepKey == "" || r.StepID == "" || r.Scope != ScopeIntegrateDev ||
		r.Resolution == nil || r.Resolution.Round < 1):
		return Approval{}, invalid("stepKey", "resolution_required")
	case r.Reason != ReasonConflictResolved && r.Resolution != nil:
		return Approval{}, invalid("resolution", "resolution_unexpected")
	}
	var res *Resolution
	if r.Resolution != nil {
		c := *r.Resolution
		c.Summary = cleanText(c.Summary, MaxResolutionSummary)
		res = &c
	}
	paths := slices.Clone(r.Paths)
	slices.Sort(paths)
	paths = slices.Compact(paths)
	if len(paths) > maxPaths {
		paths = paths[:maxPaths]
	}
	if paths == nil {
		paths = []string{}
	}
	findings := slices.Clone(r.Findings)
	if findings == nil {
		findings = []Finding{}
	}
	return Approval{ID: r.ID, ProjectID: r.ProjectID, TaskID: r.TaskID, TaskTitle: r.TaskTitle, Revision: r.Revision,
		PlanHash: r.PlanHash, Scope: r.Scope, Reason: r.Reason, StepKey: r.StepKey, StepID: r.StepID, Paths: paths, Risk: r.Risk,
		ProposedRisk: r.ProposedRisk, Findings: findings, Resolution: res, State: StatePending, RequestedAt: now}, nil
}

// cleanText keeps printable text (and line breaks) of untrusted s, trimmed and at most n runes.
func cleanText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 || r == 0x2028 || r == 0x2029 || r >= 0x202a && r <= 0x202e ||
			r >= 0x2066 && r <= 0x2069:
			return -1 // control and bidi override characters
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	if rs := []rune(s); len(rs) > n {
		s = string(rs[:n]) + "…"
	}
	return s
}

// GrantByPolicy records integrate_dev approved by the policy for an L0/L1 revision (auto-merge into dev).
func GrantByPolicy(r Request, now time.Time) (Approval, error) {
	if r.Scope != ScopeIntegrateDev || !r.Risk.IntegrateDevAutoApproved() {
		return Approval{}, invalid("scope", "policy_grant_not_allowed")
	}
	a, err := NewRequest(r, now)
	if err != nil {
		return Approval{}, err
	}
	a.State, a.Approver, a.DecidedAt = StateApproved, PolicyApprover, &now
	return a, nil
}

// CanDecide: only the platform Owner approves or rejects (Member and Project Admin get 403, KIN-A-21).
func CanDecide(owner bool) bool { return owner }

// Approver is who decides.
type Approver struct {
	ID    string
	Login string
}

// Decision is the Owner's answer for the plan revision and hash they reviewed.
type Decision struct {
	Approver Approver
	Approve  bool
	Revision int
	PlanHash string
	Comment  string // required to reject
}

// Decide approves or rejects a pending approval. The decision must name the revision and hash the approval binds
// to; anything else (or a superseded approval) is ErrStaleRevision.
func (a *Approval) Decide(d Decision, now time.Time) error {
	switch a.State {
	case StatePending:
	case StateSuperseded:
		return fmt.Errorf("approval %s: %w", a.ID, ErrStaleRevision)
	default:
		return fmt.Errorf("approval %s is %s: %w", a.ID, a.State, ErrAlreadyDecided)
	}
	if d.Revision != a.Revision || d.PlanHash != a.PlanHash {
		return fmt.Errorf("approval %s binds revision %d: %w", a.ID, a.Revision, ErrStaleRevision)
	}
	comment := strings.TrimSpace(d.Comment)
	switch {
	case d.Approver.ID == "":
		return invalid("approver", "approver_required")
	case !printable(comment, MaxCommentLen):
		return invalid("comment", "comment_format")
	case !d.Approve && comment == "":
		return invalid("comment", "comment_required")
	}
	a.State = StateRejected
	if d.Approve {
		a.State = StateApproved
	}
	a.ApproverID, a.Approver, a.Comment, a.DecidedAt = d.Approver.ID, d.Approver.Login, comment, &now
	return nil
}

// NeedsStepUp reports whether this decision needs a fresh step-up of the Owner (KIN-441): approving at L2/L3 does,
// for execute and integrate_dev alike; approving at L0/L1 and every rejection do not.
func (a Approval) NeedsStepUp(approve bool) bool { return approve && a.Risk.RequiresApproval() }

// Supersede retires a pending approval (a newer plan revision, or the task ended). Decided ones keep their record.
func (a *Approval) Supersede(now time.Time) {
	if a.State == StatePending {
		a.State, a.DecidedAt = StateSuperseded, &now
	}
}
