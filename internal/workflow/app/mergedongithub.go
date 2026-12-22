package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// A person merges a task's pull request on GitHub (KIN-611, KB KIN-A-20). The platform learns of it from:
//
//   - the webhook of the merged pull request (PullRequestMerged, in the inbox transaction);
//   - ReconcileCI: one look per pull request every mergedLookEvery minutes, spread over them, for a lost webhook; it
//     covers RUNNING tasks and tasks BLOCKED on anything as well;
//   - the merge gate and the conflict check, when GitHub's view of the pull request says it is merged.
//
// All of them only say where to look: TopicMergedCheck reads the merge from GitHub and records it, one after the other
// with the execution's merge gates (the same ordering key), so a merge of the platform's own is recorded by its gate and
// every merge once. A merge into another branch than the task's is no merge of the task; one at another commit than the
// platform checked counts, and is recorded as such. What follows a merge is the same for both (afterMerge).

// TopicMergedCheck reads whether a pull request was merged on GitHub.
const TopicMergedCheck = "workflow.merged_check"

// Audit kinds of a merge somebody else made; detail mergedBy is their GitHub login.
const (
	KindMergedOnGitHub  = "workflow.merged_on_github" // at the commit the platform checked
	KindMergedUnchecked = "workflow.merged_unchecked" // at another commit (detail mergedHead)
	KindMergedElsewhere = "workflow.merged_elsewhere" // into another branch than the task's (detail mergedInto): not done
)

// The minutes between two looks at a pull request: a refused merge is what a person resolves on GitHub.
const (
	mergedLookEvery        = 5
	mergedLookRefusedEvery = 2
)

// whyRoundEnded is told in the attempts and decisions of a round that a merge on GitHub ended.
const whyRoundEnded = "the pull request was merged meanwhile: nothing more is pushed to it"

// errMergedMeanwhile: GitHub refused a merge because the pull request had just been merged.
var errMergedMeanwhile = errors.New("the pull request was merged on GitHub meanwhile")

// PullRequestMerge is a pull request's merge as GitHub reports it: Merged only with its merge Commit (closed is not
// merged). HeadSHA and Base are what was merged and where; By is the GitHub login of who merged it ("" unknown),
// ByPlatform that it was the platform's App. Integration is the repository's integration branch.
type PullRequestMerge struct {
	Merged      bool
	Commit      string
	By          string
	ByPlatform  bool
	HeadSHA     string
	Base        string
	URL         string
	Integration string
}

// MergedOnGitHub is the answer to a merge asked for a pull request that somebody else had merged.
type MergedOnGitHub struct{ Merge PullRequestMerge }

func (m *MergedOnGitHub) Error() string { return "the pull request was merged on GitHub" }

// mergedCheckPayload is one look. Number is the merged pull request a webhook named; 0: the artifact's own.
type mergedCheckPayload struct {
	artifactRef
	Number int `json:"number,omitempty"`
}

func (s *Service) enqueueMergedCheck(ctx context.Context, key string, a domain.GitArtifact, number int) error {
	return s.enqueue(ctx, TopicMergedCheck, key, "merge/"+a.ExecutionID,
		mergedCheckPayload{artifactRef{a.ExecutionID, a.Repository, a.Branch}, number})
}

// lookForMerge queues a look at a pull request that GitHub just called merged; trigger makes it one per reason.
func (s *Service) lookForMerge(ctx context.Context, a domain.GitArtifact, trigger ...string) error {
	key := hashKey("merged-check/", append([]string{a.ExecutionID, a.Repository, a.Branch, a.HeadSHA}, trigger...)...)
	return s.Tx.InTx(ctx, func(ctx context.Context) error { return s.enqueueMergedCheck(ctx, key, a, 0) })
}

// PullRequestMerged takes a pull request merged on GitHub (a webhook, in the inbox transaction): a look is queued when
// it is an unmerged one of a task. The platform's own merges are recorded already and cost nothing.
func (s *Service) PullRequestMerged(ctx context.Context, repository, branch string, number int, delivery string) error {
	if s.ChangeSets == nil || s.Outbox == nil || branch == "" || number <= 0 {
		return nil
	}
	arts, err := s.ChangeSets.BranchArtifacts(ctx, repository, branch)
	if err != nil {
		return err
	}
	for _, a := range arts {
		if a.Merge == domain.MergeMerged || a.PRNumber > 0 && a.PRNumber != number {
			continue
		}
		key := hashKey("merged-check/", "webhook", delivery, a.ExecutionID, a.Repository, a.Branch)
		if err := s.enqueueMergedCheck(ctx, key, a, number); err != nil {
			return err
		}
	}
	return nil
}

// reconcileMerged queues the look of an artifact whose turn it is in this minute; the turns are spread by its branch, so
// the reads never come at once.
func (s *Service) reconcileMerged(ctx context.Context, a domain.GitArtifact, minute int64) (bool, error) {
	every := int64(mergedLookEvery)
	switch {
	case a.MergeCause == domain.CauseMergedElsewhere:
		return false, nil // nothing new to learn: a pull request is merged once
	case a.Merge == domain.MergeFailed:
		every = mergedLookRefusedEvery
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(a.Repository + "\x00" + a.Branch))
	if (minute+int64(h.Sum32()))%every != 0 {
		return false, nil
	}
	key := hashKey("merged-check/", "reconcile", strconv.FormatInt(minute, 10), a.ExecutionID, a.Repository, a.Branch)
	return true, s.enqueueMergedCheck(ctx, key, a, 0)
}

// HandleMergedCheck is the outbox handler of TopicMergedCheck.
func (s *Service) HandleMergedCheck(ctx context.Context, d messaging.Delivery) error {
	var p mergedCheckPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed merged check payload"))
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
	number := p.Number
	if number == 0 {
		number = a.PRNumber
	}
	switch {
	case a.Merge == domain.MergeMerged || number <= 0 || a.PRNumber > 0 && a.PRNumber != number:
		return nil // recorded already, or the work goes on in another pull request
	case a.State == domain.ArtifactOpening:
		return messaging.NotReady(errors.New("the pull request of the pushed commit is still being opened"))
	}
	m, err := s.CI.MergedPullRequest(ctx, MergeRequest{ProjectID: t.ProjectID, Repository: a.Repository, Number: number,
		HeadSHA: a.HeadSHA, Base: a.PRBase})
	if err != nil {
		if p.Number == 0 || messaging.IsPermanent(err) {
			return nil // the next look asks again; a lasting cause is told by the CI check
		}
		return err
	}
	if !m.Merged {
		return nil
	}
	return s.recordMergeOnGitHub(ctx, a, number, m)
}

// recordMergeOnGitHub records the merge m of target's pull request and goes on with the task. Whoever comes second (the
// gate, a webhook, the reconciliation) finds it recorded and changes nothing.
func (s *Service) recordMergeOnGitHub(ctx context.Context, target domain.GitArtifact, number int, m PullRequestMerge) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, t, arts, err := s.mergeScope(ctx, target.ExecutionID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		i := indexArtifact(arts, target)
		if i < 0 || arts[i].Merge == domain.MergeMerged || arts[i].PRNumber > 0 && arts[i].PRNumber != number {
			return nil
		}
		a, now := &arts[i], s.now()
		if a.PRNumber == 0 {
			// The pushed commit's pull request was merged before the platform recorded it as open.
			if m.HeadSHA != a.HeadSHA {
				return nil
			}
			if err := a.Opened(number, m.URL, m.Integration, now); err != nil {
				return err
			}
		}
		if m.Base == m.Integration && !domain.IsProtectedBranch(m.Base) {
			a.PRBase = m.Base // the repository's integration branch was changed after the pull request was opened
		}
		if m.Base != a.PRBase {
			return s.mergedElsewhere(ctx, e, t, arts, a, m)
		}
		kind, notice := KindMergedOnGitHub, domain.NoticeMergedOnGitHub
		switch {
		case m.HeadSHA != a.HeadSHA:
			kind, notice = KindMergedUnchecked, domain.NoticeMergedUnchecked
		case m.ByPlatform:
			kind, notice = KindMerged, "" // the platform's own, whose gate could not record it
		}
		a.MergedAt(m.Commit, m.HeadSHA, now)
		if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil {
			return err
		}
		entry := mergeEntry(t, *a, kind, "")
		entry.Details["mergeCommit"] = a.MergeSHA
		if m.By != "" {
			entry.Details["mergedBy"] = m.By
		}
		if m.HeadSHA != a.HeadSHA {
			entry.Details["mergedHead"] = m.HeadSHA
		}
		if !a.CIPassedOnHead() {
			entry.Details["ci"] = "not_passed"
		}
		if err := s.record(ctx, entry); err != nil {
			return err
		}
		if notice != "" {
			if err := s.mergeNotice(ctx, t, *a, notice, m); err != nil {
				return err
			}
		}
		return s.afterMerge(ctx, e, t, arts, *a, true)
	})
}

func (s *Service) mergeNotice(ctx context.Context, t domain.Task, a domain.GitArtifact, notice string, m PullRequestMerge) error {
	return s.conflictNotice(ctx, t, notice, map[string]string{"pullRequest": strconv.Itoa(a.PRNumber),
		"repository": a.Repository, "base": a.PRBase, "into": m.Base, "by": m.By, "checked": a.HeadSHA, "merged": m.HeadSHA})
}

// mergedElsewhere records that the pull request was merged into another branch: its work is not where the task has to
// bring it, so the merge is refused for good and the task waits for a person.
func (s *Service) mergedElsewhere(ctx context.Context, e domain.Execution, t domain.Task, arts []domain.GitArtifact,
	a *domain.GitArtifact, m PullRequestMerge) error {
	if a.MergeCause == domain.CauseMergedElsewhere { // told already
		if t.State != domain.TaskVerifying || !followsRun(e, t) {
			return nil
		}
		return s.goOn(ctx, e, t, arts, *a, true) // a person resumed the task: it waits for them again
	}
	a.MergeFailed(domain.CauseMergedElsewhere, fmt.Sprintf("the pull request was merged on GitHub into %q, not into %s", m.Base, a.PRBase), s.now())
	if err := s.ChangeSets.SaveArtifact(ctx, *a); err != nil {
		return err
	}
	entry := mergeEntry(t, *a, KindMergedElsewhere, a.MergeError)
	entry.Details["mergedInto"], entry.Details["mergeCommit"] = cutRunes(m.Base, 200), m.Commit
	if m.By != "" {
		entry.Details["mergedBy"] = m.By
	}
	if err := s.record(ctx, entry); err != nil {
		return err
	}
	if err := s.mergeNotice(ctx, t, *a, domain.NoticeMergedElsewhere, m); err != nil {
		return err
	}
	if !followsRun(e, t) {
		return nil
	}
	return s.goOn(ctx, e, t, arts, *a, true)
}

// followsRun reports that the execution is the open task's current run, so what happens to its pull requests moves it.
func followsRun(e domain.Execution, t domain.Task) bool {
	return e.PlanRevision == t.PlanRevision && !t.State.Terminal() &&
		(e.State == domain.ExecutionRunning || e.State == domain.ExecutionSucceeded)
}

// afterMerge is what follows the recorded merge of a, whoever made it: the release pull request, the end of a round
// that still worked on it, then the next pull request or, once all are merged, the end of the task.
func (s *Service) afterMerge(ctx context.Context, e domain.Execution, t domain.Task, arts []domain.GitArtifact,
	a domain.GitArtifact, onGitHub bool) error {
	if err := s.queueRelease(ctx, t, a); err != nil {
		return err
	}
	if !followsRun(e, t) {
		return nil
	}
	return s.goOn(ctx, e, t, arts, a, onGitHub)
}

// goOn ends the round of a's step, if one runs, and moves the task on: a's pull request is merged, here or elsewhere. A
// merge on GitHub closes the approvals of a's step; those of the whole task only when nothing is left, that is when every
// pull request is merged and no other step can publish one any more.
func (s *Service) goOn(ctx context.Context, e domain.Execution, t domain.Task, arts []domain.GitArtifact, a domain.GitArtifact,
	onGitHub bool) error {
	now := s.now()
	waiting := waitingDecisions(&e)
	ended := e.EndRound(a.StepID, whyRoundEnded, now)
	if ended != nil {
		// Saved here and not through applyExecution: the step published nothing new, so no pull request is opened.
		if err := s.Repo.SaveExecution(ctx, &e); err != nil {
			return err
		}
		if err := s.decisionsLost(ctx, waiting, &e, DecisionPRMerged, now); err != nil {
			return err
		}
		if ended.Held && s.Dispatcher != nil {
			if err := s.Dispatcher.Cancel(ctx, ended.RunnerID, a.StepID, ended.Fence, CancelReasonCancelled); err != nil {
				return fmt.Errorf("queueing the cancel of step %s: %w", a.StepID, err)
			}
		}
	}
	done := e.State == domain.ExecutionSucceeded && domain.AllMerged(arts)
	if onGitHub && s.Integrate != nil {
		if err := s.Integrate.MergedOnGitHub(ctx, t.ID, a.StepID, done); err != nil {
			return err
		}
	}
	if e.State != domain.ExecutionSucceeded { // other steps go on; what only this one waited for blocks them no more
		if ended == nil || t.State != domain.TaskBlocked || ended.Waited != t.BlockReason || waitsFor(e, t.BlockReason) {
			return nil
		}
		if err := t.Resume(now); err != nil {
			return err
		}
		return s.saveTask(ctx, &t)
	}
	if done {
		return s.completeMerged(ctx, t, arts, a.PRNumber)
	}
	return s.verifyRest(ctx, e, t, arts, a, now)
}

func waitsFor(e domain.Execution, r domain.WaitReason) bool {
	for _, st := range e.Steps {
		if st.State == domain.StepWaiting && st.WaitReason == r {
			return true
		}
	}
	return false
}

// verifyRest goes on with the pull requests that are left: the task returns to VERIFYING and to the merge gate, or
// stays (or gets) BLOCKED while one of them needs a person.
func (s *Service) verifyRest(ctx context.Context, e domain.Execution, t domain.Task, arts []domain.GitArtifact,
	a domain.GitArtifact, now time.Time) error {
	before := t.State
	if t.State == domain.TaskBlocked && t.BlockedFrom == domain.TaskRunning {
		if err := t.Resume(now); err != nil {
			return err
		}
	}
	if t.State == domain.TaskRunning {
		paused, err := s.Repo.TaskPaused(ctx, t.ID)
		if err != nil {
			return err
		}
		if !paused { // else Resume moves it on (KIN-533)
			if err := t.Transition(domain.TaskVerifying, domain.Reason{}, now); err != nil {
				return err
			}
		}
	}
	stop := restStops(e, arts, now)
	if t.State == domain.TaskBlocked && stop != stillRed { // blocked again below with what is left, or free
		if err := t.Resume(now); err != nil {
			return err
		}
	}
	if t.State == domain.TaskVerifying && stop != "" && stop != stillRed {
		if err := t.Transition(domain.TaskBlocked, domain.Reason{Code: domain.WaitCI,
			Detail: cutRunes(withMergeReport(stop, arts), domain.MaxReasonLen)}, now); err != nil {
			return err
		}
	}
	if t.State != before || t.State == domain.TaskBlocked {
		if err := s.saveTask(ctx, &t); err != nil {
			return err
		}
	}
	if t.State != domain.TaskVerifying {
		return nil
	}
	return s.enqueueMerge(ctx, hashKey("merge/", "after", e.ID, a.Repository, a.Branch, a.HeadSHA), e.ID)
}

// stillRed: a blocked task stays as it is, for the reason it has.
const stillRed = "CI holds it"

// restStops says what about the unmerged pull requests needs a person: a refused merge or a pull request that could not
// be opened (its words), or CI that is red after the last fix round or missing (stillRed: it blocked the task, or the
// next CI check does).
func restStops(e domain.Execution, arts []domain.GitArtifact, now time.Time) string {
	red := ""
	for i := range arts {
		a := &arts[i]
		if a.Merge == domain.MergeMerged {
			continue
		}
		if _, stop := domain.NextMerge(arts[i : i+1]); stop != "" {
			return stop
		}
		st := e.Step(a.StepID)
		if a.CI == domain.CIFailed && a.CIHeadSHA == a.HeadSHA && st != nil && st.CIRound >= domain.MaxCIFixRounds ||
			a.NoChecksFor(now) >= domain.NoCIBlockAfter {
			red = stillRed
		}
	}
	return red
}

// completeMerged ends the task whose pull requests are all merged, from whatever state it waits in, and announces it
// once (KIN-144: "merged" replaces "completed"). It passes through the states a merge by the gate passes.
func (s *Service) completeMerged(ctx context.Context, t domain.Task, arts []domain.GitArtifact, pr int) error {
	from, now := t.State, s.now()
	if t.State == domain.TaskBlocked {
		if err := t.Resume(now); err != nil {
			return err
		}
	}
	if t.State == domain.TaskRunning {
		if err := t.Transition(domain.TaskVerifying, domain.Reason{}, now); err != nil {
			return err
		}
	}
	if t.State != domain.TaskVerifying {
		return nil
	}
	if err := t.Transition(domain.TaskCompleted, domain.Reason{}, now); err != nil {
		return err
	}
	if err := s.saveTask(ctx, &t); err != nil {
		return err
	}
	ev := TaskEvent{Kind: EventMerged, PullRequest: pr}
	for _, a := range arts {
		if a.MergedHead != "" {
			ev.Unchecked = append(ev.Unchecked, UncheckedMerge{PullRequest: a.PRNumber, Checked: a.HeadSHA, Merged: a.MergedHead})
		}
	}
	return s.finishedAs(ctx, from, t, ev)
}
