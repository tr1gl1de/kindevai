package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Conflict resolution by the agent (KIN-389, domain/conflict.go, KB KIN-A-20). A pull request of the change set that
// conflicts with its base is found without polling:
//
//   - at the merge gate: GitHub refuses the merge (405, ErrNotMergeable) or its view of the pull request before an
//     unattended or a first merge of several repositories (CheckPullRequest) reports a conflict;
//   - when the integration branch moves: a push webhook on it queues one conflict check per open pull request of a
//     VERIFYING task (TopicConflictCheck). GitHub computes mergeability lazily: "unknown" is retried by the outbox with
//     its bounded backoff, never by a loop of ours.
//
// A conflict reopens the step for a resolution round (the task goes back to RUNNING); its end is announced in the
// task's conversation and to its audience (Telegram), and a stop blocks the task for a person with both options.

// TopicConflictCheck asks GitHub whether a pull request still merges after its base moved.
const TopicConflictCheck = "workflow.conflict_check"

// Audit kinds of conflict resolution.
const (
	KindConflictFound    = "workflow.conflict_found"    // a resolution round started
	KindConflictResolved = "workflow.conflict_resolved" // the agent's resolution was reviewed and pushed
	KindConflictStopped  = "workflow.conflict_stopped"  // the round stopped: a person decides
)

// Reason code of a merge held for the Owner's approval of a conflict resolution (KIN-389).
const ReasonResolutionNotApproved = "resolution_not_approved"

// CancelReasonConflictStopped: the conflict is not one the agent resolves by itself; the attempt is stopped.
const CancelReasonConflictStopped = "conflict_stopped"

// ErrNotMergeable: GitHub refuses to merge the pull request (405); whether it conflicts is asked separately.
var ErrNotMergeable = errors.New("GitHub refuses to merge the pull request")

// ResolutionRequest is a step's published conflict resolution as the merge gate asks about it.
type ResolutionRequest struct {
	StepID, StepKey, Repository string
	Files                       []string
	Resolution                  domain.Resolution
}

// IntegrationMoved takes a push to repository's branch (a GitHub webhook, in the inbox transaction): every open,
// unmerged pull request into that branch of a VERIFYING task gets one conflict check (of the first reconcileBatch such
// pull requests of the installation; a conflict of any other is still found by its merge gate).
func (s *Service) IntegrationMoved(ctx context.Context, repository, branch, headSHA, delivery string) error {
	if s.ChangeSets == nil || s.Outbox == nil || branch == "" || domain.IsProtectedBranch(branch) {
		return nil
	}
	arts, err := s.ChangeSets.VerifyingArtifacts(ctx, reconcileBatch)
	if err != nil {
		return err
	}
	for _, a := range arts {
		if a.Repository != repository || a.PRBase != branch {
			continue
		}
		key := hashKey("conflict-check/", delivery, headSHA, a.ExecutionID, a.Repository, a.Branch, a.HeadSHA)
		if err := s.enqueue(ctx, TopicConflictCheck, key, "", artifactRef{a.ExecutionID, a.Repository, a.Branch}); err != nil {
			return err
		}
	}
	return nil
}

// conflictCheckPayload is one conflict check. Refused (the refusal's reason) and Blocked (the task's) are set by a
// person's retry of a refused conflict (KIN-528): where the agent may not start, the check puts them back.
type conflictCheckPayload struct {
	artifactRef
	Refused string `json:"refused,omitempty"`
	Blocked string `json:"blocked,omitempty"`
}

// conflictRefused reports a merge refused for a conflict (a stopped round of before KIN-528 has no cause).
func conflictRefused(e *domain.Execution, a domain.GitArtifact) bool {
	if a.Merge != domain.MergeFailed {
		return false
	}
	st := e.Step(a.StepID)
	return a.MergeCause == domain.CauseConflict || st != nil && st.ConflictStop != ""
}

// agentMayStart reports that a retry of the artifact's refused conflict starts the agent now: a round can reopen, and
// neither the task, the project's autonomy nor the scheduler is paused. The merge gate and CI do not hold a
// resolution: it merges nothing.
func (s *Service) agentMayStart(ctx context.Context, taskID string, e *domain.Execution, a domain.GitArtifact) (bool, error) {
	if !e.CanResolveAgain(a.StepID) {
		return false, nil
	}
	if paused, err := s.Repo.TaskPaused(ctx, taskID); err != nil || paused {
		return false, err
	}
	if s.Pause != nil {
		if paused, err := s.Pause.SchedulingPaused(ctx); err != nil || paused {
			return false, err
		}
	}
	if s.Integrate == nil {
		return true, nil
	}
	paused, err := s.Integrate.AutonomyPaused(ctx, taskID)
	return !paused, err
}

// keepRefused puts a retried conflict's refusal back where the agent may not start, so that it stays on the screen.
func (s *Service) keepRefused(ctx context.Context, executionID string, target domain.GitArtifact, p conflictCheckPayload) error {
	e, t, arts, err := s.mergeScope(ctx, executionID)
	if err != nil {
		return err
	}
	i := indexArtifact(arts, target)
	if i < 0 || arts[i].HeadSHA != target.HeadSHA || arts[i].Merge == domain.MergeMerged || !currentRun(e, t) ||
		t.State != domain.TaskVerifying {
		return nil
	}
	a := &arts[i]
	a.MergeFailed(domain.CauseConflict, p.Refused, s.now())
	if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil {
		return err
	}
	return s.blockOnCI(ctx, &t, p.Blocked)
}

// errStillComputing: GitHub has not worked the pull request's mergeability out yet; the outbox asks again later.
var errStillComputing = errors.New("GitHub is still computing whether the pull request merges")

// HandleConflictCheck is the outbox handler of TopicConflictCheck.
func (s *Service) HandleConflictCheck(ctx context.Context, d messaging.Delivery) error {
	var p conflictCheckPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed conflict check payload"))
	}
	if s.ChangeSets == nil || s.CI == nil {
		return errors.New("the merge gate is not configured")
	}
	var a domain.GitArtifact
	var t domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) (err error) {
		if a, err = s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch); err != nil {
			return err
		}
		t, err = s.Repo.Task(ctx, a.TaskID)
		return err
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.State != domain.ArtifactOpen || a.Merge == domain.MergeMerged || t.State != domain.TaskVerifying {
		return nil
	}
	c, err := s.CI.CheckPullRequest(ctx, MergeRequest{ProjectID: t.ProjectID, Repository: a.Repository, Number: a.PRNumber,
		HeadSHA: a.HeadSHA, Base: a.PRBase})
	switch {
	case errors.Is(err, ErrHeadMoved):
		return nil
	case err != nil:
		return s.refusedRead(ctx, p.ExecutionID, a, err)
	case c.Merged:
		return s.lookForMerge(ctx, a, "conflict-check", d.Key)
	case c.Closed || c.BaseChanged || !c.Conflict && !c.Unknown:
		return nil
	case c.Unknown:
		return messaging.NotReady(errStillComputing)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if p.Refused == "" {
			return s.startResolution(ctx, p.ExecutionID, a, "the pull request conflicts with "+a.PRBase+" after it moved")
		}
		e, err := s.Repo.Execution(ctx, p.ExecutionID)
		if err != nil {
			return err
		}
		may, err := s.agentMayStart(ctx, t.ID, &e, a)
		if err != nil {
			return err
		}
		if !may {
			return s.keepRefused(ctx, p.ExecutionID, a, p)
		}
		return s.startResolution(ctx, p.ExecutionID, a, "a person retried the merge: the pull request conflicts with "+a.PRBase)
	})
}

// startResolution reopens the step of a conflicting artifact for a resolution round (in the caller's transaction):
// the task goes VERIFYING → RUNNING. A step whose rounds are used up stops for a person instead. Nothing happens when
// the change set moved on meanwhile.
func (s *Service) startResolution(ctx context.Context, executionID string, target domain.GitArtifact, why string) error {
	e, t, arts, err := s.mergeScope(ctx, executionID)
	if err != nil {
		return err
	}
	i := indexArtifact(arts, target)
	if i < 0 || arts[i].HeadSHA != target.HeadSHA || arts[i].Merge == domain.MergeMerged || !currentRun(e, t) ||
		t.State != domain.TaskVerifying {
		return nil
	}
	a := arts[i]
	if st := e.Step(a.StepID); st != nil && st.ConflictRound >= domain.MaxConflictRounds && !st.ConflictAllowed {
		st.ConflictStop = domain.ConflictStopRounds // Retry merge then allows one more round
		if err := s.Repo.SaveExecution(ctx, &e); err != nil {
			return err
		}
		why := fmt.Sprintf("the agent already resolved conflicts of this pull request %d times", domain.MaxConflictRounds)
		return s.conflictStopped(ctx, executionID, a, domain.ConflictStopRounds, why)
	}
	err = s.applyExecution(ctx, e, func(_ context.Context, e *domain.Execution, now time.Time) error {
		return e.ReopenForConflict(a.StepID, now)
	})
	if err != nil {
		return err
	}
	now := s.now()
	if t, err = s.Repo.Task(ctx, t.ID); err != nil {
		return err
	}
	if err := t.Transition(domain.TaskRunning, domain.Reason{}, now); err != nil {
		return err
	}
	if err := s.saveTask(ctx, &t); err != nil {
		return err
	}
	if a.MergeHeld("the agent resolves a merge conflict with "+a.PRBase, now) {
		if err := s.ChangeSets.SaveArtifact(ctx, a); err != nil {
			return err
		}
	}
	entry := mergeEntry(t, a, KindConflictFound, why)
	ex, err := s.Repo.Execution(ctx, executionID)
	if err != nil {
		return err
	}
	entry.Details["round"] = strconv.Itoa(ex.Step(a.StepID).ConflictRound)
	return s.record(ctx, entry)
}

// RecordConflicts stores what a resolving attempt's merge left (workspace.prepared) and stops the round when the
// conflict is not one the agent resolves by itself: the runner is told to stop the attempt, the step goes back to its
// published work and the task is blocked for a person (resolutionsEnded).
func (s *Service) RecordConflicts(ctx context.Context, stepID, runnerID string, fence int64, files []domain.ConflictFile, total int) error {
	return s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		stop, why, err := e.RecordConflicts(stepID, runnerID, fence, files, total)
		if err != nil || stop == "" {
			return err
		}
		if err := e.StopResolution(stepID, stop, why, now); err != nil {
			return err
		}
		if s.Dispatcher == nil {
			return nil
		}
		return s.Dispatcher.Cancel(ctx, runnerID, stepID, fence, CancelReasonConflictStopped)
	})
}

// resolutionsEnded follows the steps whose conflict resolution round ended in this change (before → e), after the
// task was synced: a published resolution is announced; a stopped one blocks the task for a person.
func (s *Service) resolutionsEnded(ctx context.Context, before, e *domain.Execution) error {
	if s.ChangeSets == nil {
		return nil
	}
	for i := range e.Steps {
		st := &e.Steps[i]
		was := before.Step(st.ID)
		if was == nil || !was.Resolving || st.Resolving {
			continue
		}
		a, err := s.stepArtifact(ctx, e, st)
		if err != nil || a == nil {
			return err
		}
		if st.ConflictStop != "" {
			if err := s.conflictStopped(ctx, e.ID, *a, st.ConflictStop, stopWhy(st)); err != nil {
				return err
			}
			continue
		}
		if err := s.conflictResolved(ctx, e, st, *a); err != nil {
			return err
		}
	}
	return nil
}

// stepArtifact is the change set entry the step published (nil when it has none).
func (s *Service) stepArtifact(ctx context.Context, e *domain.Execution, st *domain.Step) (*domain.GitArtifact, error) {
	all, err := s.ChangeSets.TaskArtifacts(ctx, e.TaskID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ExecutionID == e.ID && all[i].StepID == st.ID {
			return &all[i], nil
		}
	}
	return nil, nil
}

// stopWhy says in plain words why the step's latest round stopped, from its last attempt's error (which may quote
// test output or paths: that stays in the attempt's log, never in what a person is asked).
func stopWhy(st *domain.Step) string {
	last := ""
	if n := len(st.Attempts); n > 0 {
		last = st.Attempts[n-1].Error
	}
	switch {
	case st.ConflictStop == domain.ConflictStopTooLarge || st.ConflictStop == domain.ConflictStopProtected:
		return last // the limits' own plain words (CheckConflicts)
	case strings.Contains(last, "conflicts are not resolved"):
		return "the agent could not resolve the conflict: some of it was still unresolved after its attempts"
	case strings.Contains(last, "tests failed"):
		return "the agent resolved the conflict, but the project's tests failed after it every time"
	case strings.Contains(last, "review still requests changes"):
		return "the independent review kept asking for changes to the agent's resolution"
	case strings.Contains(last, "is not in the work branch"):
		return "the agent dropped the merge instead of resolving it"
	}
	return "the agent could not finish the resolution"
}

// ConflictOptions is what the person is told they can do about a conflict the agent stopped on.
const ConflictOptions = "The pull request is unchanged. Options: (1) Retry merge: the agent resolves it anyway, " +
	"beyond its limits, and the merge then waits for the Owner's approval; (2) resolve it yourself: merge %s into %s " +
	"on GitHub or locally and merge the pull request there: the task notices the merge and goes on"

// conflictStopped records that a round stopped (or could not start): the merge is refused with why, the task is
// BLOCKED for a person (reason ci) with both options, and the conversation and the task's audience are told.
func (s *Service) conflictStopped(ctx context.Context, executionID string, a domain.GitArtifact, code, why string) error {
	_, t, arts, err := s.mergeScope(ctx, executionID)
	if err != nil {
		return err
	}
	i := indexArtifact(arts, a)
	if i < 0 {
		return nil
	}
	cur := &arts[i]
	now := s.now()
	cur.MergeFailed(domain.CauseConflict, "merge conflict with "+cur.PRBase+": "+why, now)
	if err := s.ChangeSets.SaveArtifact(ctx, *cur); err != nil {
		return err
	}
	entry := withReasonCode(mergeEntry(t, *cur, KindConflictStopped, why), code)
	if err := s.record(ctx, entry); err != nil {
		return err
	}
	msg := fmt.Sprintf("Merge conflict of %s (%s) with %s: %s. "+ConflictOptions, cur.Repository, cur.Branch, cur.PRBase,
		why, cur.PRBase, cur.Branch)
	if err := s.blockOnCI(ctx, &t, withMergeReport(msg, arts)); err != nil {
		return err
	}
	e, err := s.Repo.Execution(ctx, executionID)
	if err != nil {
		return err
	}
	files := plaintext.ShownPaths(e.Step(cur.StepID).Conflicts) // KIN-620: as a person reads them
	if err := s.notify(ctx, t, TaskEvent{Kind: EventConflictStopped, Seq: hashKey("", executionID, cur.StepID,
		strconv.Itoa(e.Step(cur.StepID).ConflictRound), code), Reason: code, PullRequest: cur.PRNumber,
		Count: len(files), Names: firstNames(files)}); err != nil {
		return err
	}
	return s.conflictNotice(ctx, t, domain.NoticeConflictStopped, map[string]string{"code": code, "base": cur.PRBase,
		"branch": cur.Branch, "repository": cur.Repository, "files": strings.Join(firstNames(files), ", "),
		"pullRequest": strconv.Itoa(cur.PRNumber), "why": why})
}

// conflictResolved records and announces a published resolution.
func (s *Service) conflictResolved(ctx context.Context, e *domain.Execution, st *domain.Step, a domain.GitArtifact) error {
	t, err := s.Repo.Task(ctx, e.TaskID)
	if err != nil {
		return err
	}
	r, _ := st.LastResolution()
	files := plaintext.ShownPaths(st.Conflicts)
	entry := mergeEntry(t, a, KindConflictResolved, "")
	entry.Details["round"] = strconv.Itoa(st.ConflictRound)
	auditapp.AddList(entry.Details, "files", files)
	if err := s.record(ctx, entry); err != nil {
		return err
	}
	if err := s.notify(ctx, t, TaskEvent{Kind: EventConflictResolved, Seq: hashKey("", e.ID, st.ID,
		strconv.Itoa(st.ConflictRound)), PullRequest: a.PRNumber, Count: len(st.Conflicts), Names: firstNames(files)}); err != nil {
		return err
	}
	return s.conflictNotice(ctx, t, domain.NoticeConflictResolved, map[string]string{"base": a.PRBase, "branch": a.Branch,
		"repository": a.Repository, "files": strings.Join(firstNames(files), ", "), "count": strconv.Itoa(len(st.Conflicts)),
		"pullRequest": strconv.Itoa(a.PRNumber), "tests": r.Tests, "reviewed": strconv.FormatBool(r.Approved),
		"summary": r.Summary, "round": strconv.Itoa(st.ConflictRound)})
}

// firstNames bounds the file names an announcement lists.
func firstNames(files []string) []string {
	return files[:min(len(files), MaxArtifactNames)]
}

// conflictNotice adds a system message about the conflict to the task's conversation (its plan discussion), when the
// platform keeps one; the UI words it in the reader's language from the notice code and its details.
func (s *Service) conflictNotice(ctx context.Context, t domain.Task, notice string, details map[string]string) error {
	if s.Discussion == nil {
		return nil
	}
	m := domain.NewTaskNotice(s.NewID(), t.ID, t.PlanRevision, notice, details, s.now())
	return s.Discussion.CreateMessage(ctx, &m)
}

// resolutionGate asks the approvals context whether the step's published conflict resolution may be merged ("" why: it
// may, or there is none); in the merge gate's transaction.
func (s *Service) resolutionGate(ctx context.Context, t domain.Task, e domain.Execution, a domain.GitArtifact) (string, error) {
	st := e.Step(a.StepID)
	if st == nil {
		return "", nil
	}
	r, ok := st.LastResolution()
	if !ok {
		return "", nil
	}
	allowed, why, err := s.Integrate.AuthorizeResolution(ctx, t.ID, ResolutionRequest{StepID: st.ID, StepKey: st.Key,
		Repository: a.Repository, Files: plaintext.ShownPaths(st.Conflicts), Resolution: r})
	if err != nil || allowed {
		return "", err
	}
	if why == "" {
		why = "the conflict resolution is not approved"
	}
	return why, nil
}

// allowConflictRounds records a person's "Retry merge" on refused artifacts whose conflict resolution stopped: where
// the agent may start, the next round may run beyond the limits (and its merge then needs the Owner). It returns the
// artifacts refused for a conflict. In the caller's transaction.
func (s *Service) allowConflictRounds(ctx context.Context, taskID string, arts []domain.GitArtifact) ([]domain.GitArtifact, error) {
	var conflicts []domain.GitArtifact
	for _, a := range arts {
		if a.Merge != domain.MergeFailed {
			continue
		}
		e, err := s.Repo.Execution(ctx, a.ExecutionID)
		if err != nil {
			return nil, err
		}
		if !conflictRefused(&e, a) {
			continue
		}
		conflicts = append(conflicts, a)
		may, err := s.agentMayStart(ctx, taskID, &e, a)
		if err != nil {
			return nil, err
		}
		if may && e.Step(a.StepID).AllowConflictRound() {
			if err := s.Repo.SaveExecution(ctx, &e); err != nil { // only the leave: no state of the run changes
				return nil, err
			}
		}
	}
	return conflicts, nil
}
