package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The CI fix loop and the policy-gated merge into the integration branch (KIN-37, domain/ci.go). CI results reach
// the execution in two ways, both through the outbox (handlers call GitHub, never the webhook transaction):
//
//   - CIEvent: a completed check suite on a branch of the change set (the GitHub webhook handler, in the inbox
//     transaction) queues a CI check of that artifact; such CI is the execution's, not the Alert Center's (KIN-60).
//   - ReconcileCI: every ReconcileCIEvery the open, unmerged artifacts of VERIFYING tasks (and of tasks BLOCKED on CI)
//     get a CI check too, so a lost webhook, an Owner's later integrate_dev approval or a green re-run is picked up.
//
// HandleCICheck reads the status of all checks on the artifact's head: failed starts a CI fix round (or blocks the
// task once the budget is spent), passed queues the merge gate (HandleMerge).

// Outbox topics of the CI loop and the merge.
const (
	TopicCICheck = "workflow.ci_check"
	TopicMerge   = "workflow.merge"
)

// Audit kinds of the CI loop and the merge.
const (
	KindCIFailed          = "workflow.ci_failed"
	KindCIFixStarted      = "workflow.ci_fix_started"
	KindCIBudgetExhausted = "workflow.ci_budget_exhausted"
	KindMergeHeld         = "workflow.merge_held"
	KindMerged            = "workflow.merged"
	KindMergeRefused      = "workflow.merge_refused"
	KindMergeFailed       = "workflow.merge_failed"
	KindCIMissing         = "workflow.ci_missing"       // KIN-105: no check run on the head within NoCIBlockAfter
	KindCIResumed         = "workflow.ci_resumed"       // KIN-105: the Owner resumed a task blocked on CI
	KindMergeRetried      = "workflow.merge_retried"    // KIN-105: the Owner retried a refused merge
	KindMergedWithoutCI   = "workflow.merge_without_ci" // KIN-113: the Owner merges pull requests without CI checks
)

// ReconcileCIEvery is the period of the CI reconciliation; reconcileBatch bounds the artifacts checked per pass.
const (
	ReconcileCIEvery = time.Minute
	reconcileBatch   = 1000
)

// ErrHeadMoved: the pull request's head is no longer the commit the platform published and CI checked; it is not
// merged (someone pushed to the branch, or GitHub answered 409).
var ErrHeadMoved = errors.New("the pull request's head moved away from the checked commit")

// CIStatus is the combined status of all checks on a commit; Detail names the failed ones (untrusted text from
// GitHub, bounded by the adapter), Output is their output title and summary, told only to the CI fix round's
// implementer (KIN-106: never in audit entries, block reasons or the API). NoChecks: pending because the commit has
// no check run at all (KIN-105).
type CIStatus struct {
	State    domain.CIState
	Detail   string
	Output   string
	NoChecks bool
}

// MergeRequest asks to merge pull request Number of the project's Repository into Base with a merge commit, only
// while its head is HeadSHA.
type MergeRequest struct {
	ProjectID  string
	Repository string
	Number     int
	HeadSHA    string
	Base       string
}

// CIChecks is the integrations context's GitHub App as the CI loop needs it. MergePullRequest returns the merge
// commit; ErrHeadMoved when the head is not HeadSHA; domain.ErrProtectedBranch for a main/master base; errors
// marked messaging.Permanent cannot be fixed by retrying (not mergeable, repository gone).
type CIChecks interface {
	CIStatus(ctx context.Context, projectID, repository, headSHA string) (CIStatus, error)
	MergePullRequest(ctx context.Context, r MergeRequest) (string, error)
	// CheckPullRequest reads what the check runs of the head do not tell, before a merge nobody approved (KIN-291).
	CheckPullRequest(ctx context.Context, r MergeRequest) (PullRequestCheck, error)
	// MergedPullRequest reads whether the pull request is merged on GitHub, by whom and what (KIN-611): one call.
	// MergePullRequest answers *MergedOnGitHub when somebody else had merged it.
	MergedPullRequest(ctx context.Context, r MergeRequest) (PullRequestMerge, error)
}

// PullRequestCheck is GitHub's own view of a pull request. Commit statuses of CI services that do not use check
// runs show up only here.
type PullRequestCheck struct {
	Clean    bool // nothing on the pull request is failing, pending or missing
	NotGreen bool // a check or commit status on the head is not green
	Unknown  bool // GitHub has not worked it out yet
	HasCI    bool // the base branch has check runs or workflow files: the repository does have CI
	Conflict bool // it conflicts with its base
	Blocked  bool // a rule of the repository holds it: a required review or check that has not passed
	Behind   bool // KIN-436: its branch is behind its base and the repository requires it to be up to date
	Draft    bool // KIN-436: it is a draft
	Merged   bool // somebody merged it on GitHub
	// Closed without a merge, or targeting another branch now (KIN-528): never merged, whatever else it says.
	Closed, BaseChanged bool
}

// Allowance is the autonomy setting that allowed an automatic action: who made it and when (KIN-291).
type Allowance struct {
	By string
	At time.Time
}

// MergeGrant is the merge gate's answer. Basis says who allows the merge (owner, risk_policy, autonomy); "" when it
// must not happen now, because it is not approved or (Paused) the project's automatic merges are paused.
type MergeGrant struct {
	Basis    string
	Paused   bool
	Autonomy *Allowance // set when nobody approved the merge and the project's autonomy allows it
}

// NoCIChecksConfigured is the reason a merge did not wait for CI by the project's setting (KIN-436): the repository
// has no check run, commit status, workflow or required check at all.
const NoCIChecksConfigured = "no CI checks configured"

// Automatic actions as IntegrateGate records them.
const (
	AutoMerge          = "merge"
	AutoMergeWithoutCI = "merge_without_ci"
)

// IntegrateGate is the approvals context's say over merges, each call in the use case's transaction.
type IntegrateGate interface {
	// AuthorizeMerge decides whether the task's current plan revision may be merged into dev now: approved by the
	// Owner, granted by the risk policy (L0/L1) or by the project's autonomy.
	AuthorizeMerge(ctx context.Context, taskID string) (MergeGrant, error)
	// MayMergeWithoutCI: a repository without CI may be merged like after a green CI (KIN-436: unless its project
	// requires CI, is paused or the task asks the Owner); nil when it may not. The merge itself still needs
	// AuthorizeMerge.
	MayMergeWithoutCI(ctx context.Context, taskID, repository string) (*Allowance, error)
	// AutonomyPaused reports the pause of the task's project (KIN-291), without deciding anything.
	AutonomyPaused(ctx context.Context, taskID string) (bool, error)
	// Merged records a merge (AutoMerge, AutoMergeWithoutCI) the autonomy allowed.
	Merged(ctx context.Context, taskID, action, repository, head string, by Allowance) error
	// MayOpenReleasePR: the repository's setting wants a pull request into main/master after the task's merge
	// (KIN-292); nil when it does not. ReleasePROpened records it.
	MayOpenReleasePR(ctx context.Context, taskID, repository string) (*Allowance, error)
	ReleasePROpened(ctx context.Context, taskID, repository, head, url string, by Allowance) error
	// AutoActions names what the platform did for the task without asking.
	AutoActions(ctx context.Context, taskID string) ([]string, error)
	// AuthorizeResolution decides whether a step's conflict resolution may be merged (KIN-389): within the task's
	// autonomy, or approved by the Owner (asked once); why says what holds it.
	AuthorizeResolution(ctx context.Context, taskID string, r ResolutionRequest) (ok bool, why string, err error)
	// MergedOnGitHub closes the pending approvals somebody's merge on GitHub made moot (KIN-611), with that reason and
	// not as approved: those of the step, or with done (every pull request is merged) all of the task.
	MergedOnGitHub(ctx context.Context, taskID, stepID string, done bool) error
}

type artifactRef struct {
	ExecutionID string `json:"executionId"`
	Repository  string `json:"repository"`
	Branch      string `json:"branch"`
}

type mergePayload struct {
	ExecutionID string `json:"executionId"`
}

func hashKey(prefix string, parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return prefix + hex.EncodeToString(h.Sum(nil))
}

func (s *Service) enqueueCICheck(ctx context.Context, key string, a domain.GitArtifact) error {
	return s.enqueue(ctx, TopicCICheck, key, "", artifactRef{a.ExecutionID, a.Repository, a.Branch})
}

// enqueueMerge queues the merge gate of an execution. Several triggers may see the same green CI (the webhook and
// the reconciliation), so the gates of one execution run one after the other: the next one finds the merge recorded
// and asks GitHub for nothing (KIN-301).
func (s *Service) enqueueMerge(ctx context.Context, key, executionID string) error {
	return s.enqueue(ctx, TopicMerge, key, "merge/"+executionID, mergePayload{executionID})
}

func (s *Service) enqueue(ctx context.Context, topic, key, ordering string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: topic, Key: key, Payload: b,
		OrderingKey: ordering}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", topic, err)
	}
	return nil
}

// CIEvent takes a completed CI run on branch of repository (a GitHub webhook, in the inbox transaction). It reports
// whether the branch is one the platform published (then its CI belongs to the execution, not the Alert Center) and
// queues a CI check of its open, unmerged artifacts.
func (s *Service) CIEvent(ctx context.Context, repository, branch, headSHA, delivery string) (bool, error) {
	if s.ChangeSets == nil || s.Outbox == nil || branch == "" {
		return false, nil
	}
	arts, err := s.ChangeSets.BranchArtifacts(ctx, repository, branch)
	if err != nil {
		return false, err
	}
	for _, a := range arts {
		if a.State != domain.ArtifactOpen || a.Merge == domain.MergeMerged || a.MergeCause == domain.CauseMergedElsewhere {
			continue
		}
		key := hashKey("ci-check/", delivery, a.ExecutionID, a.Repository, a.Branch, headSHA)
		if err := s.enqueueCICheck(ctx, key, a); err != nil {
			return true, err
		}
	}
	return len(arts) > 0, nil
}

// ReconcileCI queues a CI check of every open, unmerged artifact of a VERIFYING task or of a task BLOCKED on CI
// (one per artifact and ReconcileCIEvery window), and now and then a look whether somebody merged it on GitHub
// (reconcileMerged).
func (s *Service) ReconcileCI(ctx context.Context) error {
	if s.ChangeSets == nil || s.Outbox == nil || s.CI == nil {
		return nil
	}
	minute := s.now().Unix() / int64(ReconcileCIEvery/time.Second)
	window := strconv.FormatInt(minute, 10)
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		arts, err := s.ChangeSets.VerifyingArtifacts(ctx, reconcileBatch)
		if err != nil {
			return err
		}
		for _, a := range arts {
			if a.MergeCause == domain.CauseMergedElsewhere {
				continue // merged for good: neither CI nor another look changes that, a person decides
			}
			if looked, err := s.reconcileMerged(ctx, a, minute); err != nil {
				return err
			} else if looked && a.Merge == domain.MergeFailed {
				continue // CI changes nothing about a refused merge: the look takes the place of this CI read
			}
			key := hashKey("ci-check/", "reconcile", window, a.ExecutionID, a.Repository, a.Branch, a.HeadSHA)
			if err := s.enqueueCICheck(ctx, key, a); err != nil {
				return err
			}
		}
		if arts, err = s.ChangeSets.WorkingArtifacts(ctx, reconcileBatch); err != nil {
			return err
		}
		for _, a := range arts {
			if _, err := s.reconcileMerged(ctx, a, minute); err != nil {
				return err
			}
		}
		return nil
	})
}

// ciRelevant reports a task whose CI the loop follows: VERIFYING, or BLOCKED on CI (a green re-run resumes it).
func ciRelevant(t domain.Task) bool {
	return t.State == domain.TaskVerifying || t.State == domain.TaskBlocked && t.BlockReason == domain.WaitCI
}

// HandleCICheck is the outbox handler of TopicCICheck: it reads the combined CI status of the artifact's head and
// acts on it (fix round, block, merge gate). Results of a head that is no longer the artifact's are dropped.
func (s *Service) HandleCICheck(ctx context.Context, d messaging.Delivery) error {
	var p artifactRef
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed CI check payload"))
	}
	if s.ChangeSets == nil || s.CI == nil {
		return errors.New("the CI loop is not configured")
	}
	var a domain.GitArtifact
	var task domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if a, err = s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch); err != nil {
			return err
		}
		task, err = s.Repo.Task(ctx, a.TaskID)
		return err
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil // gone (task deleted)
	}
	if err != nil {
		return err
	}
	if a.State != domain.ArtifactOpen || a.Merge == domain.MergeMerged || !ciRelevant(task) {
		return nil
	}
	if a.MergeCause == domain.CauseMergedElsewhere { // KIN-611: its CI says nothing any more
		if task.State != domain.TaskVerifying {
			return nil
		}
		// A person resumed the task or retried the merge. The look takes the merge if its branch is the integration branch
		// by now; after it the gate blocks the task again otherwise.
		if err := s.lookForMerge(ctx, a, "ci-check", d.Key); err != nil {
			return err
		}
		return s.Tx.InTx(ctx, func(ctx context.Context) error {
			return s.enqueueMerge(ctx, hashKey("merge/", d.Key), a.ExecutionID)
		})
	}
	st, err := s.CI.CIStatus(ctx, task.ProjectID, a.Repository, a.HeadSHA)
	if err != nil {
		return s.refusedRead(ctx, p.ExecutionID, a, err)
	}
	waive, noWaiver, noWaiverCode, err := s.mayWaiveCI(ctx, task, a, st)
	if err != nil {
		return s.refusedRead(ctx, p.ExecutionID, a, err)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		cur, err := s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch)
		if err != nil {
			return err
		}
		t, err := s.Repo.Task(ctx, cur.TaskID)
		if err != nil {
			return err
		}
		if cur.HeadSHA != a.HeadSHA || cur.Merge == domain.MergeMerged || cur.MergeCause == domain.CauseMergedElsewhere ||
			!ciRelevant(t) {
			return nil // a fix round pushed a new head or it was merged meanwhile, or the task moved on
		}
		now := s.now()
		var changed bool
		if st.NoChecks && st.State == domain.CIPending {
			changed = cur.RecordNoChecks(a.HeadSHA, now)
		} else {
			changed = cur.RecordCI(a.HeadSHA, st.State, st.Detail, now)
		}
		if st.State == domain.CIPassed && cur.Merge == domain.MergeFailed && t.State == domain.TaskVerifying {
			cur.Merge, cur.MergeError, cur.MergeCause, changed = "", "", "", true // the Owner resumed the task: try the merge again
		}
		if changed {
			if err := s.ChangeSets.SaveArtifact(ctx, cur); err != nil {
				return err
			}
		}
		switch st.State {
		case domain.CIFailed:
			if t.State != domain.TaskVerifying {
				return nil // a fix round runs, or the Owner has it (BLOCKED)
			}
			// A new failure, or one still there after the Owner resumed the task: a fix round, or blocked again
			// once the rounds are used up (a fix round makes the task RUNNING, so this never repeats one).
			return s.ciFailed(ctx, &t, cur, st.Output, now)
		case domain.CIPassed:
			if t.State == domain.TaskBlocked {
				if cur.Merge == domain.MergeFailed {
					return nil // a refused merge waits for the Owner
				}
				// Another pull request of the task holds it: waking it now would only block it again (KIN-327).
				_, _, arts, err := s.mergeScope(ctx, cur.ExecutionID)
				if err != nil {
					return err
				}
				if next, hold, stop := domain.NextTogether(arts); next == nil || hold != "" || stop != "" {
					return nil
				}
				if err := t.Resume(now); err != nil {
					return err
				}
				if err := s.saveTask(ctx, &t); err != nil {
					return err
				}
			}
			return s.enqueueMerge(ctx, hashKey("merge/", d.Key), cur.ExecutionID)
		case domain.CIPending:
			if waive && t.State == domain.TaskVerifying && !cur.CIWaivedOnHead() {
				if err := cur.WaiveCIByPolicy(now); err != nil {
					return err
				}
				if err := s.ChangeSets.SaveArtifact(ctx, cur); err != nil {
					return err
				}
			}
			if t.State == domain.TaskVerifying && cur.CIWaivedOnHead() {
				// The Owner (KIN-113) or the project's autonomy merges this head without CI: the merge gate, not another block.
				return s.enqueueMerge(ctx, hashKey("merge/", d.Key), cur.ExecutionID)
			}
			if t.State != domain.TaskVerifying || cur.NoChecksFor(now) < domain.NoCIBlockAfter {
				return nil
			}
			// A repository without CI: nothing is merged without a green check, the Owner decides.
			why := fmt.Sprintf("no CI check runs on %s (%s) for %s: the repository seems to have no CI, and nothing is "+
				"merged without it; add CI and resume, or the Owner merges it without CI", cur.Branch, cur.HeadSHA,
				domain.NoCIBlockAfter)
			code := ReasonNoCI
			if noWaiver != "" {
				why += " (a repository without CI checks is merged by itself, but " + noWaiver + ")"
				code = noWaiverCode // KIN-436: what GitHub holds it for, translated in the audit view
			}
			if err := s.blockOnCI(ctx, &t, why); err != nil {
				return err
			}
			return s.record(ctx, withReasonCode(mergeEntry(t, cur, KindCIMissing, why), code))
		}
		return nil
	})
}

// ciFailed starts a CI fix round of the artifact's step in its execution (task VERIFYING → RUNNING), or blocks the
// task once the CI fix rounds are used up.
func (s *Service) ciFailed(ctx context.Context, t *domain.Task, a domain.GitArtifact, output string, now time.Time) error {
	entry := auditapp.Entry{Actor: auditapp.System(), ProjectID: t.ProjectID, Subject: auditSubjectTaskPrefix + t.ID,
		Kind: KindCIFailed, Details: map[string]string{"repository": a.Repository, "branch": a.Branch, "head": a.HeadSHA,
			"pullRequest": strconv.Itoa(a.PRNumber), "checks": a.CIDetail}}
	if err := s.record(ctx, entry); err != nil {
		return err
	}
	e, err := s.Repo.Execution(ctx, a.ExecutionID)
	if err != nil {
		return err
	}
	if e.PlanRevision != t.PlanRevision || e.State != domain.ExecutionSucceeded {
		return nil // not the task's current run
	}
	feedback := fmt.Sprintf("Pull request #%d (%s, commit %s): %s", a.PRNumber, a.Branch, a.HeadSHA, a.CIDetail)
	if output != "" {
		feedback += "\n\nOutput of the failed checks:\n" + output
	}
	var exhausted bool
	var round int
	err = s.applyExecution(ctx, e, func(_ context.Context, e *domain.Execution, now time.Time) error {
		err := e.ReopenForCI(a.StepID, feedback, now)
		if errors.Is(err, domain.ErrCIBudgetExhausted) {
			exhausted = true
			return nil
		}
		if err == nil {
			round = e.Step(a.StepID).CIRound // read right after the reopen, not through a shared slice (KIN-343)
		}
		return err
	})
	if err != nil {
		return err
	}
	if exhausted {
		msg := fmt.Sprintf("CI still fails on %s after %d CI fix rounds: %s", a.Branch, domain.MaxCIFixRounds, a.CIDetail)
		_, _, arts, err := s.mergeScope(ctx, a.ExecutionID)
		if err != nil {
			return err
		}
		msg = withMergeReport(msg, arts)
		if err := t.Transition(domain.TaskBlocked, domain.Reason{Code: domain.WaitCI, Detail: cutRunes(msg, domain.MaxReasonLen)}, now); err != nil {
			return err
		}
		if err := s.saveTask(ctx, t); err != nil {
			return err
		}
		entry.Kind = KindCIBudgetExhausted
		return s.record(ctx, entry)
	}
	if err := t.Transition(domain.TaskRunning, domain.Reason{}, now); err != nil {
		return err
	}
	if err := s.saveTask(ctx, t); err != nil {
		return err
	}
	entry.Kind = KindCIFixStarted
	entry.Details["round"] = strconv.Itoa(round)
	return s.record(ctx, entry)
}

// HandleMerge is the outbox handler of TopicMerge: the merge gate of an execution's change set. It merges the next
// artifact in order when its CI passed on its head, its reviewed head is the published one and integrate_dev is
// allowed; then queues the next one, and completes the task once all are merged. A refused merge (head moved, not
// mergeable, main/master) is recorded, audited and blocks the task (reason ci); nothing is merged blindly.
func (s *Service) HandleMerge(ctx context.Context, d messaging.Delivery) error {
	var p mergePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed merge payload"))
	}
	if s.ChangeSets == nil || s.CI == nil || s.Integrate == nil {
		return errors.New("the merge gate is not configured")
	}
	var req MergeRequest
	var target domain.GitArtifact
	var grant MergeGrant
	var withoutCI *Allowance
	var first bool // the first merge of a change set over several repositories (KIN-327)
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, t, arts, err := s.mergeScope(ctx, p.ExecutionID)
		if err != nil || t.State != domain.TaskVerifying || !currentRun(e, t) {
			return err
		}
		next, hold, stop := domain.NextTogether(arts)
		if stop != "" {
			return s.blockOnCI(ctx, &t, withMergeReport(stop, arts))
		}
		if next == nil {
			return nil
		}
		now := s.now()
		why, code := "", ""
		if grant, err = s.Integrate.AuthorizeMerge(ctx, t.ID); err != nil {
			return err
		}
		switch {
		case grant.Paused:
			why, code = "automatic merges of this project are paused: the Owner resumes them", ReasonAutonomyPaused
		case grant.Basis == "":
			why = fmt.Sprintf("integrate_dev is not approved: the Owner approves the merge of this plan revision into %s", next.PRBase)
			code = ReasonIntegrateDevNotApproved
		}
		if pub, ok := e.Step(next.StepID).Published(); !ok || pub.HeadSHA != next.HeadSHA {
			why, code = "the pull request's head is not the reviewed and published commit", ReasonHeadNotPublished
		}
		if why == "" && hold != "" {
			why, code = hold, ReasonOthersNotReady
		}
		if why == "" { // KIN-389: a conflict resolution is new code; it merges within the autonomy or once approved
			rwhy, err := s.resolutionGate(ctx, t, e, *next)
			if err != nil {
				return err
			}
			if rwhy != "" {
				why, code = rwhy, ReasonResolutionNotApproved
			}
		}
		if why == "" && next.CIWaivedByPolicy {
			if withoutCI, err = s.Integrate.MayMergeWithoutCI(ctx, t.ID, next.Repository); err != nil {
				return err
			}
			if withoutCI == nil { // tightened since: the next CI check goes on as without the setting
				next.DropPolicyWaiver(now)
				return s.ChangeSets.SaveArtifact(ctx, *next)
			}
		}
		if why != "" {
			if !next.MergeHeld(why, now) {
				return nil
			}
			if err := s.ChangeSets.SaveArtifact(ctx, *next); err != nil {
				return err
			}
			return s.record(ctx, withReasonCode(mergeEntry(t, *next, KindMergeHeld, why), code))
		}
		target, first = *next, domain.SeveralRepositories(arts) && !domain.MergeStarted(arts)
		req = MergeRequest{ProjectID: t.ProjectID, Repository: next.Repository, Number: next.PRNumber,
			HeadSHA: next.HeadSHA, Base: next.PRBase}
		return nil
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil || req.Number == 0 {
		return err
	}
	if waived := !target.CIPassedOnHead(); waived {
		// Merge without CI (KIN-113): only while the head still has no check run at all. CI that appeared meanwhile
		// is followed instead (a CI check records it: red → fix round, green → this gate again).
		st, err := s.CI.CIStatus(ctx, req.ProjectID, req.Repository, req.HeadSHA)
		if err != nil {
			return s.refusedRead(ctx, p.ExecutionID, target, err)
		}
		if !st.NoChecks || st.State != domain.CIPending {
			key := hashKey("ci-check/", "waiver", d.Key, target.Repository, target.Branch, target.HeadSHA)
			return s.Tx.InTx(ctx, func(ctx context.Context) error {
				return s.enqueueCICheck(ctx, key, target)
			})
		}
	}
	if grant.Autonomy != nil || withoutCI != nil {
		if ok, err := s.checkUnattended(ctx, p.ExecutionID, target, req, withoutCI != nil); err != nil || !ok {
			return err
		}
	}
	if first {
		if ok, err := s.othersReady(ctx, p.ExecutionID, target); err != nil || !ok {
			return err
		}
	}
	// Asking GitHub took time: a pause, a tighter setting, a red CI or a cancellation that came meanwhile still stops
	// this merge.
	if ok, err := s.stillAllowed(ctx, p.ExecutionID, target, withoutCI != nil); err != nil || !ok {
		return err
	}
	sha, err := s.CI.MergePullRequest(ctx, req)
	if m := (*MergedOnGitHub)(nil); errors.As(err, &m) { // KIN-611: not the platform's merge, whatever allowed ours
		return s.recordMergeOnGitHub(ctx, target, target.PRNumber, m.Merge)
	}
	var view PullRequestCheck // GitHub's view of a pull request it refused to merge: what explains an unexplained 405
	// A closed or retargeted pull request is not asked about: a conflict with the wrong base is nobody's to resolve.
	if errors.Is(err, ErrNotMergeable) && !neverMergeable(err) {
		// KIN-389: a merge GitHub refuses may conflict with the base: the agent resolves it. GitHub may still be working
		// the pull request out (or the base just moved, KIN-364): the outbox runs the gate again later, bounded.
		c, cerr := s.CI.CheckPullRequest(ctx, req)
		gone, _ := c.neverMergeable()
		switch {
		case cerr == nil && c.Merged: // somebody was faster: the gate runs again and finds the merge
			return messaging.NotReady(errMergedMeanwhile)
		case cerr == nil && gone != "": // closed or retargeted: its mergeability is nobody's to resolve or wait for
		case cerr == nil && c.Conflict:
			return s.Tx.InTx(ctx, func(ctx context.Context) error {
				return s.startResolution(ctx, p.ExecutionID, target, "GitHub refused the merge: the pull request conflicts with "+req.Base)
			})
		case cerr == nil && c.Unknown:
			return messaging.NotReady(errStillComputing)
		case cerr != nil && !errors.Is(cerr, ErrHeadMoved) && !messaging.IsPermanent(cerr):
			return cerr
		}
		if view = c; errors.Is(cerr, ErrHeadMoved) {
			err = errors.Join(err, cerr)
		}
	}
	refused := errors.Is(err, domain.ErrProtectedBranch)
	if err != nil && !refused && !errors.Is(err, ErrHeadMoved) && !messaging.IsPermanent(err) {
		return err // transient: the outbox retries
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, t, arts, serr := s.mergeScope(ctx, p.ExecutionID)
		if serr != nil {
			return serr
		}
		i := indexArtifact(arts, target)
		if i < 0 || arts[i].Merge == domain.MergeMerged {
			return nil
		}
		if arts[i].HeadSHA != target.HeadSHA {
			if err != nil {
				return nil
			}
			// The change set moved on while GitHub merged the checked head: keep the record of what was merged.
			entry := mergeEntry(t, target, KindMerged, "merged while the change set moved to "+arts[i].HeadSHA)
			entry.Details["mergeCommit"] = sha
			return s.record(ctx, entry)
		}
		a, now := &arts[i], s.now()
		if err != nil {
			kind := KindMergeFailed
			if refused {
				kind = KindMergeRefused
			}
			a.MergeFailed(mergeCause(err, view), err.Error(), now)
			if serr := s.ChangeSets.SaveArtifact(ctx, *a); serr != nil {
				return serr
			}
			if serr := s.record(ctx, mergeEntry(t, *a, kind, a.MergeError)); serr != nil {
				return serr
			}
			if !currentRun(e, t) {
				return nil
			}
			return s.blockOnCI(ctx, &t, withMergeReport(fmt.Sprintf("the merge of %s (%s) failed: %s", a.Repository, a.Branch, a.MergeError), arts))
		}
		a.Merged(sha, now)
		if serr := s.ChangeSets.SaveArtifact(ctx, *a); serr != nil {
			return serr
		}
		entry := mergeEntry(t, *a, KindMerged, "")
		entry.Details["mergeCommit"] = a.MergeSHA
		entry.Details["approvedBy"] = grant.Basis
		if !target.CIPassedOnHead() {
			entry.Details["ciWaived"] = "true"
			if withoutCI != nil {
				entry.Details["ciWaivedReason"] = NoCIChecksConfigured
			}
		}
		if grant.Autonomy != nil {
			if serr := s.Integrate.Merged(ctx, t.ID, AutoMerge, a.Repository, a.HeadSHA, *grant.Autonomy); serr != nil {
				return serr
			}
		}
		if withoutCI != nil {
			if serr := s.Integrate.Merged(ctx, t.ID, AutoMergeWithoutCI, a.Repository, a.HeadSHA, *withoutCI); serr != nil {
				return serr
			}
		}
		if serr := s.record(ctx, entry); serr != nil {
			return serr
		}
		return s.afterMerge(ctx, e, t, arts, *a, false)
	})
}

// stillAllowed reads the task, its change set and the gate once more right before the merge. A "no" needs no record
// here: whatever changed them recorded it, or the next CI check comes to the gate again, which does.
func (s *Service) stillAllowed(ctx context.Context, executionID string, a domain.GitArtifact, withoutCI bool) (ok bool, err error) {
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, t, arts, err := s.mergeScope(ctx, executionID)
		if err != nil || t.State != domain.TaskVerifying || !currentRun(e, t) {
			return err
		}
		if next, hold, _ := domain.NextTogether(arts); next == nil || hold != "" || next.Repository != a.Repository || next.Branch != a.Branch ||
			next.HeadSHA != a.HeadSHA {
			return nil
		}
		g, err := s.Integrate.AuthorizeMerge(ctx, a.TaskID)
		if err != nil || g.Basis == "" {
			return err
		}
		if why, err := s.resolutionGate(ctx, t, e, a); err != nil || why != "" {
			return err
		}
		if withoutCI {
			may, err := s.Integrate.MayMergeWithoutCI(ctx, a.TaskID, a.Repository)
			if err != nil || may == nil {
				return err
			}
		}
		ok = true
		return nil
	})
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil // the task was deleted meanwhile
	}
	return ok, err
}

// mayWaiveCI decides, before the transaction that records a CI result, whether the artifact is merged without CI
// (KIN-291, KIN-436): the head has had no check run for NoCIMergeAfter, the project does not require CI and GitHub
// confirms that there is nothing to wait for. why says what GitHub objects to.
func (s *Service) mayWaiveCI(ctx context.Context, t domain.Task, a domain.GitArtifact, st CIStatus) (ok bool, why, code string, err error) {
	if s.Integrate == nil || !st.NoChecks || t.State != domain.TaskVerifying || a.CIWaivedOnHead() ||
		a.NoChecksFor(s.now()) < domain.NoCIMergeAfter {
		return false, "", "", nil
	}
	var may *Allowance
	if err := s.Tx.InTx(ctx, func(ctx context.Context) (err error) {
		may, err = s.Integrate.MayMergeWithoutCI(ctx, t.ID, a.Repository)
		return err
	}); err != nil || may == nil {
		return false, "", "", err
	}
	c, err := s.CI.CheckPullRequest(ctx, MergeRequest{ProjectID: t.ProjectID, Repository: a.Repository, Number: a.PRNumber,
		HeadSHA: a.HeadSHA, Base: a.PRBase})
	if errors.Is(err, ErrHeadMoved) {
		return false, "the pull request's head moved", ReasonNoCI, nil
	}
	if err != nil || c.Merged { // merged on GitHub: nothing is left to waive
		return false, "", "", err
	}
	why, code = c.withoutCIObjection()
	return why == "", why, code, nil
}

// withoutCIObjection says why a pull request without check runs is not one of a repository without CI ("": it is),
// with its reason code.
func (c PullRequestCheck) withoutCIObjection() (why, code string) {
	switch {
	case c.HasCI:
		return "the target branch has CI checks or workflows, so this repository does have CI", ReasonHasCI
	case c.Draft:
		return "the pull request is a draft on GitHub", ReasonDraft
	case c.Behind:
		return "the pull request's branch is behind its base, and GitHub requires it to be up to date", ReasonBranchBehind
	case c.Blocked:
		return "a required check or review is configured on GitHub and has not passed yet", ReasonRequiredMissing
	case c.NotGreen:
		return "a status on the pull request is not green", ReasonStatusNotGreen
	case !c.Clean:
		return "GitHub does not report the pull request as ready to merge", ReasonNotReady
	}
	return "", ""
}

// checkUnattended asks GitHub once more before a merge the Owner did not approve (KIN-291): a commit status that is
// not green holds it (and blocks the task after NoCIBlockAfter), and a waiver of CI must still be justified.
func (s *Service) checkUnattended(ctx context.Context, executionID string, target domain.GitArtifact, req MergeRequest,
	withoutCI bool) (bool, error) {
	c, err := s.CI.CheckPullRequest(ctx, req)
	if errors.Is(err, ErrHeadMoved) {
		return true, nil // the merge itself refuses a moved head and records it
	}
	if err != nil {
		return false, s.refusedRead(ctx, executionID, target, err)
	}
	if c.Merged {
		return true, nil // somebody merged it on GitHub: the merge finds that and records it
	}
	if cause, why := c.neverMergeable(); cause != "" {
		return false, s.refuseMerge(ctx, executionID, target, cause, why)
	}
	if c.Conflict { // KIN-389
		return false, s.Tx.InTx(ctx, func(ctx context.Context) error {
			return s.startResolution(ctx, executionID, target, "the pull request conflicts with "+target.PRBase)
		})
	}
	why, code := "", ReasonStatusNotGreen
	switch {
	case c.NotGreen:
		why = "a status on the pull request is not green"
	case c.Unknown:
		why, code = "GitHub is still checking the pull request", ReasonStillChecking
	}
	if withoutCI && why == "" {
		why, code = c.withoutCIObjection()
	}
	if why == "" {
		return true, nil
	}
	return false, s.holdMerge(ctx, executionID, target, why, code, withoutCI)
}

// holdMerge records that GitHub's view of the pull request holds the merge; after NoCIBlockAfter for the same reason the task
// is blocked for the Owner. dropWaiver takes back the autonomy's waiver of CI.
func (s *Service) holdMerge(ctx context.Context, executionID string, target domain.GitArtifact, why, code string, dropWaiver bool) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		_, t, arts, err := s.mergeScope(ctx, executionID)
		if err != nil {
			return err
		}
		i := indexArtifact(arts, target)
		if i < 0 || arts[i].HeadSHA != target.HeadSHA || arts[i].Merge == domain.MergeMerged {
			return nil
		}
		a, now := &arts[i], s.now()
		if a.HeldFor(why, now) >= domain.NoCIBlockAfter {
			// Recorded as refused, so a green check run does not resume the task by itself: the Owner retries the merge.
			a.MergeFailed(heldCause(code), why, now)
			if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil {
				return err
			}
			if err := s.record(ctx, withReasonCode(mergeEntry(t, *a, KindMergeFailed, why), code)); err != nil {
				return err
			}
			return s.blockOnCI(ctx, &t, withMergeReport(fmt.Sprintf("%s (%s): %s", a.Repository, a.Branch, why), arts))
		}
		held := a.MergeHeld(why, now)
		if dropped := dropWaiver && a.DropPolicyWaiver(now); !held && !dropped {
			return nil
		}
		if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil || !held {
			return err
		}
		return s.record(ctx, withReasonCode(mergeEntry(t, *a, KindMergeHeld, why), code))
	})
}

// othersReady asks GitHub about every pull request of a change set over several repositories right before its first merge
// (KIN-327): a conflict, a rule or a red status found now holds all of them, found later it would leave half of the task
// merged. A pull request whose head moved can never be merged: that blocks the task at once, with nothing merged.
func (s *Service) othersReady(ctx context.Context, executionID string, first domain.GitArtifact) (bool, error) {
	var t domain.Task
	var arts []domain.GitArtifact
	if err := s.Tx.InTx(ctx, func(ctx context.Context) (err error) {
		_, t, arts, err = s.mergeScope(ctx, executionID)
		return err
	}); err != nil {
		return false, err
	}
	for _, a := range arts {
		c, err := s.CI.CheckPullRequest(ctx, MergeRequest{ProjectID: t.ProjectID, Repository: a.Repository, Number: a.PRNumber,
			HeadSHA: a.HeadSHA, Base: a.PRBase})
		if errors.Is(err, ErrHeadMoved) {
			if a.Repository == first.Repository && a.Branch == first.Branch {
				continue // its own merge refuses it and records why
			}
			return false, s.refuseMerge(ctx, executionID, a, domain.CauseHeadMoved, err.Error())
		}
		if err != nil {
			return false, s.refusedRead(ctx, executionID, a, err)
		}
		why, code := "", ReasonStatusNotGreen
		switch {
		case c.Merged && a.Repository == first.Repository && a.Branch == first.Branch: // its own merge finds that
		case c.Merged: // KIN-611: what was merged there is recorded first; the gate runs again after it
			return false, s.lookForMerge(ctx, a, "gate", first.HeadSHA)
		case c.Closed || c.BaseChanged:
			cause, why := c.neverMergeable()
			return false, s.refuseMerge(ctx, executionID, a, cause, why)
		case c.Conflict: // KIN-389: the agent resolves it (one repository at a time, in merge order) before any merge
			return false, s.Tx.InTx(ctx, func(ctx context.Context) error {
				return s.startResolution(ctx, executionID, a, "it conflicts with "+a.PRBase)
			})
		case c.Draft, c.Behind:
			why, code = c.withoutCIObjection()
		case c.Blocked:
			why, code = "a rule of the repository holds it on GitHub: a required review or check", ReasonRequiredMissing
		case c.NotGreen:
			why = "a status on the pull request is not green"
		case c.Unknown:
			why, code = "GitHub is still checking the pull request", ReasonStillChecking
		case a.CIWaivedByPolicy:
			why, code = c.withoutCIObjection()
		}
		if why != "" {
			return false, s.holdMerge(ctx, executionID, a, why, code, a.CIWaivedByPolicy)
		}
	}
	return true, nil
}

// refuseMerge records that the pull request cannot be merged and blocks the task for the Owner.
func (s *Service) refuseMerge(ctx context.Context, executionID string, target domain.GitArtifact, cause domain.MergeCause, why string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, t, arts, err := s.mergeScope(ctx, executionID)
		if err != nil {
			return err
		}
		i := indexArtifact(arts, target)
		if i < 0 || arts[i].HeadSHA != target.HeadSHA || arts[i].Merge == domain.MergeMerged || !currentRun(e, t) ||
			t.State != domain.TaskVerifying { // already stopped: a later read adds nothing
			return nil
		}
		a := &arts[i]
		a.MergeFailed(cause, why, s.now())
		if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil {
			return err
		}
		if err := s.record(ctx, mergeEntry(t, *a, KindMergeFailed, a.MergeError)); err != nil {
			return err
		}
		return s.blockOnCI(ctx, &t, withMergeReport(fmt.Sprintf("%s cannot be merged: %s", a.Name(), a.MergeError), arts))
	})
}

// withMergeReport adds what is merged and what is not to the reason a task is blocked with, when only a part of it is merged.
// The report matters more than the end of a long reason.
func withMergeReport(why string, arts []domain.GitArtifact) string {
	report := domain.PartlyMerged(arts)
	if report == "" {
		return why
	}
	return cutRunes(why, max(domain.MaxReasonLen-len([]rune(report))-2, 200)) + ". " + report
}

// mergeScope loads the execution, its task and its change set (in order) for the merge gate.
func (s *Service) mergeScope(ctx context.Context, executionID string) (domain.Execution, domain.Task, []domain.GitArtifact, error) {
	e, err := s.Repo.Execution(ctx, executionID)
	if err != nil {
		return e, domain.Task{}, nil, err
	}
	t, err := s.Repo.Task(ctx, e.TaskID)
	if err != nil {
		return e, t, nil, err
	}
	all, err := s.ChangeSets.TaskArtifacts(ctx, t.ID)
	if err != nil {
		return e, t, nil, err
	}
	var arts []domain.GitArtifact
	for _, a := range all {
		if a.ExecutionID == e.ID {
			arts = append(arts, a)
		}
	}
	return e, t, domain.MergeOrder(e, arts), nil
}

// currentRun reports the task's finished current run: only its change set may be merged.
func currentRun(e domain.Execution, t domain.Task) bool {
	return e.State == domain.ExecutionSucceeded && e.PlanRevision == t.PlanRevision
}

func indexArtifact(arts []domain.GitArtifact, a domain.GitArtifact) int {
	for i, x := range arts {
		if x.Repository == a.Repository && x.Branch == a.Branch {
			return i
		}
	}
	return -1
}

// blockOnCI blocks a VERIFYING task for the Owner (reason ci); an alert follows from saveTask.
func (s *Service) blockOnCI(ctx context.Context, t *domain.Task, why string) error {
	if t.State != domain.TaskVerifying {
		return nil
	}
	if err := t.Transition(domain.TaskBlocked, domain.Reason{Code: domain.WaitCI, Detail: cutRunes(why, domain.MaxReasonLen)}, s.now()); err != nil {
		return err
	}
	return s.saveTask(ctx, t)
}

func mergeEntry(t domain.Task, a domain.GitArtifact, kind, why string) auditapp.Entry {
	d := map[string]string{"repository": a.Repository, "branch": a.Branch, "head": a.HeadSHA,
		"pullRequest": strconv.Itoa(a.PRNumber), "base": a.PRBase}
	if why != "" {
		d["reason"] = why
	}
	return auditapp.Entry{Actor: auditapp.System(), Kind: kind, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: d}
}

// Reason codes of the merge gate's audit events (detail reasonCode, KIN-204): the audit view translates them; the
// English reason text stays beside them as the fallback.
const (
	ReasonIntegrateDevNotApproved = "integrate_dev_not_approved"
	ReasonHeadNotPublished        = "head_not_published"
	ReasonStillChecking           = "still_checking" // GitHub has not worked the pull request out yet (KIN-528)
	ReasonNoCI                    = "no_ci"
	ReasonAutonomyPaused          = "autonomy_paused"  // KIN-291
	ReasonStatusNotGreen          = "status_not_green" // KIN-291: GitHub shows a status that is not green
	ReasonOthersNotReady          = "others_not_ready" // KIN-327: the first merge waits for every pull request of the task
	// KIN-436: why a pull request without check runs is not one of a repository without CI.
	ReasonHasCI           = "has_ci"           // the base branch has checks or workflows
	ReasonRequiredMissing = "required_missing" // a required check or review has not passed
	ReasonBranchBehind    = "branch_behind"    // the branch is behind its base, which must be up to date
	ReasonDraft           = "draft"            // the pull request is a draft
	ReasonNotReady        = "not_ready"        // GitHub does not call it ready to merge
)

// withReasonCode adds the reason's code to an audit entry's details.
func withReasonCode(e auditapp.Entry, code string) auditapp.Entry {
	if code != "" {
		e.Details["reasonCode"] = code
	}
	return e
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
