package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// byPerson is a merge of head into dev made by alice on GitHub.
func byPerson(head string) PullRequestMerge {
	return PullRequestMerge{Merged: true, Commit: "gh-" + head, By: "alice", HeadSHA: head, Base: "dev", Integration: "dev"}
}

// onGitHub makes the repository's pull request merged on GitHub: every read of it says so.
func (e ciEnv) onGitHub(repository string, m PullRequestMerge) {
	e.ci.mu.Lock()
	defer e.ci.mu.Unlock()
	if e.ci.onGitHub == nil {
		e.ci.onGitHub = map[string]PullRequestMerge{}
	}
	e.ci.onGitHub[repository] = m
	if e.ci.mergeErrs == nil {
		e.ci.mergeErrs = map[string]error{}
	}
	e.ci.mergeErrs[repository] = &MergedOnGitHub{Merge: m}
}

// webhook delivers GitHub's "pull request merged" of the artifact.
func (e ciEnv) webhook(t *testing.T, a domain.GitArtifact, number int, delivery string) {
	t.Helper()
	if err := e.svc.PullRequestMerged(t.Context(), a.Repository, a.Branch, number, delivery); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
}

func count[T comparable](list []T, v T) int {
	n := 0
	for _, x := range list {
		if x == v {
			n++
		}
	}
	return n
}

// finishedOnce checks the task completed with one "merged" event and one merge in the journal, of kind.
func (e conflictEnv) finishedOnce(t *testing.T, taskID, kind string) {
	t.Helper()
	if tk, _ := e.state(t, taskID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s (%s)", tk.State, tk.Reason.Detail)
	}
	if k := e.events.kinds(); count(k, EventMerged) != 1 || slices.Contains(k, EventCompleted) {
		t.Fatalf("events %v", k)
	}
	if k := e.audit.kinds(); count(k, kind) != 1 || kind != KindMerged && slices.Contains(k, KindMerged) {
		t.Fatalf("audit %v", k)
	}
}

// AC (KIN-611): a person merges the task's pull request on GitHub while it waits for an approval: the webhook leads to
// a completed task, the journal says who merged it and that it was not the platform and not an approval. The webhook
// again, and the reconciliation after it, change nothing.
func TestAMergeOnGitHubCompletesTheTask(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	e.gate.set(false)
	task, a := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, a, "green")
	e.onGitHub("api", byPerson("h1"))
	e.webhook(t, a, a.PRNumber, "d1")
	e.finishedOnce(t, task.ID, KindMergedOnGitHub)
	got := e.audit.last(KindMergedOnGitHub)
	if got.Details["mergedBy"] != "alice" || got.Details["mergeCommit"] != "gh-h1" || got.Details["approvedBy"] != "" || got.Details["ci"] != "" {
		t.Fatalf("audit %+v", got)
	}
	if x := e.artifact(t, task.ID); x.Merge != domain.MergeMerged || x.MergeSHA != "gh-h1" || len(e.ci.merged()) != 0 {
		t.Fatalf("artifact %+v, merges asked %v", x, e.ci.merged())
	}
	if !slices.Equal(e.gate.closed, []string{a.StepID + " true"}) || len(e.gate.recorded) != 0 {
		t.Fatalf("approvals closed %v, autonomy recorded %v", e.gate.closed, e.gate.recorded)
	}
	if n := e.notes.codes(); !slices.Equal(n, []string{domain.NoticeMergedOnGitHub}) {
		t.Fatalf("notices %v", n)
	}
	e.webhook(t, a, a.PRNumber, "d2")
	e.reconcile(t)
	e.finishedOnce(t, task.ID, KindMergedOnGitHub)
}

// AC (KIN-611): without a webhook the reconciliation finds the merge within mergedLookEvery minutes, also of a BLOCKED
// task, and looks at a pull request at most once in that time.
func TestAMergeOnGitHubIsFoundByTheReconciliation(t *testing.T) {
	t.Parallel()
	t.Run("waiting", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		e.gate.set(false)
		task, _ := e.opened(t)
		for range mergedLookEvery * 2 {
			e.reconcile(t)
			e.clock.Add(ReconcileCIEvery)
		}
		if e.ci.looks != 2 {
			t.Fatalf("%d looks in %d minutes", e.ci.looks, mergedLookEvery*2)
		}
		e.onGitHub("api", byPerson("h1"))
		for range mergedLookEvery {
			e.reconcile(t)
			e.clock.Add(ReconcileCIEvery)
		}
		e.finishedOnce(t, task.ID, KindMergedOnGitHub)
		if got := e.audit.last(KindMergedOnGitHub); got.Details["ci"] != "not_passed" {
			t.Fatalf("CI had not passed: %+v", got.Details)
		}
	})
	t.Run("blocked on a refused merge", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, _ := e.refused(t)
		e.onGitHub("api", byPerson("h1"))
		for range mergedLookRefusedEvery {
			e.reconcile(t)
			e.clock.Add(ReconcileCIEvery)
		}
		e.finishedOnce(t, task.ID, KindMergedOnGitHub)
	})
}

// AC (KIN-611): closed without a merge, or merged without a merge commit yet, is not merged; neither is a pull request
// of another number on the same branch, nor a read that failed.
func TestAClosedPullRequestIsNotMerged(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	e.gate.set(false)
	task, a := e.opened(t)
	e.webhook(t, a, a.PRNumber, "d1") // GitHub does not confirm it
	e.onGitHub("api", byPerson("h1"))
	e.webhook(t, a, a.PRNumber+1, "d2")
	e.ci.onGitHubErr = messaging.Permanent(errors.New("no access"))
	e.webhook(t, a, a.PRNumber, "d3")
	e.ci.onGitHubErr = errors.New("503")
	if err := e.svc.PullRequestMerged(t.Context(), a.Repository, a.Branch, a.PRNumber, "d4"); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err == nil {
		t.Fatal("a failed read of a webhook's merge must be retried")
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskVerifying || e.artifact(t, task.ID).Merge == domain.MergeMerged {
		t.Fatalf("task %s", tk.State)
	}
}

// AC (KIN-611): a merge of another commit than the platform checked finishes the task and is told apart; one into
// another branch is no merge of the task: it waits for a person, told once.
func TestAMergeOfAnotherCommitOrIntoAnotherBranchIsSaidAsItIs(t *testing.T) {
	t.Parallel()
	t.Run("another commit", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, a := e.opened(t)
		e.onGitHub("api", byPerson("h9"))
		e.webhook(t, a, a.PRNumber, "d1")
		e.finishedOnce(t, task.ID, KindMergedUnchecked)
		if got := e.audit.last(KindMergedUnchecked); got.Details["mergedHead"] != "h9" {
			t.Fatalf("audit %+v", got.Details)
		}
		if n := e.notes.codes(); !slices.Equal(n, []string{domain.NoticeMergedUnchecked}) {
			t.Fatalf("notices %v", n)
		}
		if x := e.artifact(t, task.ID); x.HeadSHA != "h1" || x.MergedHead != "h9" {
			t.Fatalf("artifact %+v", x)
		}
		if ev := e.events.of(EventMerged); len(ev[0].Unchecked) != 1 || ev[0].Unchecked[0] != (UncheckedMerge{a.PRNumber, "h1", "h9"}) {
			t.Fatalf("event %+v", ev)
		}
	})
	t.Run("another branch", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, a := e.opened(t)
		m := byPerson("h1")
		m.Base = "release"
		e.onGitHub("api", m)
		e.webhook(t, a, a.PRNumber, "d1")
		e.webhook(t, a, a.PRNumber, "d2")
		tk, _ := e.state(t, task.ID)
		if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI || !strings.Contains(tk.Reason.Detail, `"release"`) {
			t.Fatalf("task %s %s %q", tk.State, tk.BlockReason, tk.Reason.Detail)
		}
		x := e.artifact(t, task.ID)
		if x.Merge != domain.MergeFailed || x.MergeCause != domain.CauseMergedElsewhere || count(e.audit.kinds(), KindMergedElsewhere) != 1 ||
			slices.Contains(e.events.kinds(), EventMerged) {
			t.Fatalf("artifact %+v audit %v events %v", x, e.audit.kinds(), e.events.kinds())
		}
		looks, reads := e.ci.looks, 0
		e.ci.onStatus = func() { reads++ }
		for range mergedLookEvery {
			e.reconcile(t)
			e.clock.Add(ReconcileCIEvery)
		}
		e.webhook(t, a, a.PRNumber, "d3")
		if _, err := e.svc.CIEvent(t.Context(), a.Repository, a.Branch, a.HeadSHA, "red"); err != nil {
			t.Fatal(err)
		}
		if err := e.drain(t); err != nil {
			t.Fatal(err)
		}
		if e.ci.looks != looks+1 || reads != 0 { // the webhook's look only
			t.Fatalf("%d more looks, %d CI reads", e.ci.looks-looks, reads)
		}
		// Resume and retry ask GitHub once and leave the task waiting for the person, never VERIFYING without an end.
		for _, act := range []func(context.Context, auth.Principal, string) (domain.Task, error){e.svc.ResumeCIAs, e.svc.RetryMergeAs} {
			if _, err := act(t.Context(), owner, task.ID); err != nil {
				t.Fatal(err)
			}
			if err := e.drain(t); err != nil {
				t.Fatal(err)
			}
			if tk, _ := e.state(t, task.ID); tk.State != domain.TaskBlocked || !strings.Contains(tk.Reason.Detail, `"release"`) || reads != 0 {
				t.Fatalf("task %s %q, %d CI reads", tk.State, tk.Reason.Detail, reads)
			}
			e.clock.Add(time.Second)
		}
		if count(e.audit.kinds(), KindMergedElsewhere) != 1 {
			t.Fatalf("told again: %v", e.audit.kinds())
		}
		// The integration branch of the repository becomes that branch: the retry takes the merge.
		m.Integration = "release"
		e.onGitHub("api", m)
		if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.drain(t); err != nil {
			t.Fatal(err)
		}
		e.finishedOnce(t, task.ID, KindMergedOnGitHub)
		if x := e.artifact(t, task.ID); x.PRBase != "release" {
			t.Fatalf("base %q", x.PRBase)
		}
	})
}

// Review of KIN-611: the integration branch was changed after the pull request was opened: a merge into the current one
// counts, a merge into main or master never does, whatever the repository says.
func TestAMergeIntoTheCurrentIntegrationBranchCounts(t *testing.T) {
	t.Parallel()
	for base, want := range map[string]domain.TaskState{"develop": domain.TaskCompleted, "main": domain.TaskBlocked, "master": domain.TaskBlocked} {
		e := newConflictEnv()
		task, a := e.opened(t)
		m := byPerson("h1")
		m.Base, m.Integration = base, base
		e.onGitHub("api", m)
		e.webhook(t, a, a.PRNumber, "d1")
		tk, _ := e.state(t, task.ID)
		if x := e.artifact(t, task.ID); tk.State != want || (x.PRBase == base) != (want == domain.TaskCompleted) {
			t.Errorf("%s: task %s base %q", base, tk.State, x.PRBase)
		}
	}
}

// AC (KIN-611): with several repositories the task ends only when all are merged; the rest goes on through the gate.
func TestAMergeOnGitHubOfOneRepositoryLetsTheRestGoOn(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	api := e.art(t, task.ID, "api")
	e.onGitHub("api", byPerson("h-api"))
	e.webhook(t, api, api.PRNumber, "d1")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskVerifying || !slices.Equal(e.gate.closed, []string{api.StepID + " false"}) {
		t.Fatalf("task %s, approvals %v", tk.State, e.gate.closed)
	}
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPassed}, "d2")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.mergedRepositories() != "web" {
		t.Fatalf("task %s, merged by the platform %q", tk.State, e.mergedRepositories())
	}
	if k := e.audit.kinds(); count(k, KindMergedOnGitHub) != 1 || count(k, KindMerged) != 1 {
		t.Fatalf("audit %v", k)
	}
}

// AC (KIN-611): the pull request that blocked a task over two repositories is merged by a person: the task is unblocked
// and the platform merges the other one.
func TestAMergeOnGitHubOfTheBlockedRepositoryUnblocksTheRest(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.mu.Lock()
	e.ci.mergeErrs = map[string]error{"api": messaging.Permanent(errors.New("GitHub refused the merge"))}
	e.ci.mu.Unlock()
	e.bothGreen(t, task, "d1")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskBlocked {
		t.Fatalf("task %s", tk.State)
	}
	api := e.art(t, task.ID, "api")
	e.onGitHub("api", byPerson("h-api"))
	e.webhook(t, api, api.PRNumber, "d2")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.art(t, task.ID, "web").Merge != domain.MergeMerged {
		t.Fatalf("task %s (%s)", tk.State, tk.Reason.Detail)
	}
}

// stoppedRound checks that the round assigned as as is over: its runner was told to stop and its reports are refused.
func (e conflictEnv) stoppedRound(t *testing.T, as Assignment) {
	t.Helper()
	want := as.StepID + "/" + strconv.FormatInt(as.Fence, 10) + " " + CancelReasonCancelled
	if cmds := e.disp.take(); !slices.ContainsFunc(cmds, func(c string) bool { return strings.HasPrefix(c, "cancel") && strings.Contains(c, want) }) {
		t.Fatalf("commands %v, want the cancel of %s", cmds, want)
	}
	if err := e.svc.CompleteStep(t.Context(), as.StepID, "r1", as.Fence); err == nil {
		t.Fatal("a report of the stopped round was taken")
	}
	if err := e.svc.RecordPush(t.Context(), as.StepID, "r1", as.Fence, domain.Push{Repository: "api", Branch: "feature/x", HeadSHA: "h2"}); err == nil {
		t.Fatal("a push of the stopped round was taken")
	}
	e.schedule(t)
	if more := e.disp.takeAssigned(); len(more) != 0 {
		t.Fatalf("assigned after the merge: %+v", more)
	}
}

// AC (KIN-611): the merge comes while an agent works on the pull request (CI fix, rework, conflict): the round is
// stopped, its reports count no more, nothing is pushed or opened, and the task completes.
func TestAMergeOnGitHubStopsTheRunningRound(t *testing.T) {
	t.Parallel()
	for name, begin := range map[string]func(*testing.T, conflictEnv) (domain.Task, domain.GitArtifact){
		"ci fix": func(t *testing.T, e conflictEnv) (domain.Task, domain.GitArtifact) {
			task, a := e.opened(t)
			e.ci.set("h1", CIStatus{State: domain.CIFailed, Detail: "unit failed"})
			e.ciEvent(t, a, "red")
			return task, a
		},
		"rework": func(t *testing.T, e conflictEnv) (domain.Task, domain.GitArtifact) {
			task, a := e.opened(t)
			if _, err := e.svc.ReopenForRework(t.Context(), task.ID, 1, "rename it"); err != nil {
				t.Fatal(err)
			}
			return task, a
		},
		"conflict": func(t *testing.T, e conflictEnv) (domain.Task, domain.GitArtifact) {
			task, a := e.conflicting(t)
			e.ciEvent(t, a, "green")
			return task, a
		},
	} {
		for _, started := range []bool{true, false} {
			t.Run(name+" started="+strconv.FormatBool(started), func(t *testing.T) {
				t.Parallel()
				e := newConflictEnv()
				task, a := begin(t, e)
				if tk, ex := e.state(t, task.ID); tk.State != domain.TaskRunning || ex.State != domain.ExecutionRunning {
					t.Fatalf("no round runs: %s %s", tk.State, ex.State)
				}
				var as Assignment
				if started {
					e.schedule(t)
					got := e.disp.takeAssigned()
					if len(got) != 1 {
						t.Fatalf("assigned %+v", got)
					}
					as = got[0]
					if err := e.svc.StartStep(t.Context(), as.StepID, "r1", as.Fence); err != nil {
						t.Fatal(err)
					}
				}
				topics := count(e.topics(), TopicOpenPullRequest)
				e.onGitHub("api", byPerson("h1"))
				e.webhook(t, a, a.PRNumber, "merged")
				e.finishedOnce(t, task.ID, KindMergedOnGitHub)
				_, ex := e.state(t, task.ID)
				if s := ex.Steps[0]; ex.State != domain.ExecutionSucceeded || s.State != domain.StepSucceeded || s.Resolving || s.PublishedHead() != "h1" {
					t.Fatalf("execution %s step %+v", ex.State, s)
				}
				if started {
					e.stoppedRound(t, as)
				}
				if n := count(e.topics(), TopicOpenPullRequest); n != topics {
					t.Fatal("a pull request was asked for after the merge")
				}
				if slices.Contains(e.notes.codes(), domain.NoticeConflictResolved) {
					t.Fatal("the stopped round is told as a resolved conflict")
				}
			})
		}
	}
}

// AC (KIN-611): the race with the platform's own merge has one result, whoever is recorded first.
func TestTheRaceWithThePlatformsMergeHasOneResult(t *testing.T) {
	t.Parallel()
	t.Run("the person was faster", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, a := e.opened(t)
		e.onGitHub("api", byPerson("h1"))
		e.ci.set("h1", CIStatus{State: domain.CIPassed})
		e.ciEvent(t, a, "green") // the gate asks for the merge and hears that it is done
		e.webhook(t, a, a.PRNumber, "d1")
		e.finishedOnce(t, task.ID, KindMergedOnGitHub)
		if len(e.gate.recorded) != 0 {
			t.Fatalf("counted as the platform's: %v", e.gate.recorded)
		}
	})
	t.Run("the platform was faster", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, a := e.opened(t)
		e.ci.set("h1", CIStatus{State: domain.CIPassed})
		e.ciEvent(t, a, "green")
		e.onGitHub("api", PullRequestMerge{Merged: true, Commit: "merge-h1", By: "kindevai[bot]", ByPlatform: true, HeadSHA: "h1", Base: "dev"})
		looks := e.ci.looks
		e.webhook(t, a, a.PRNumber, "own")
		e.finishedOnce(t, task.ID, KindMerged)
		if e.ci.looks != looks {
			t.Fatal("the webhook of the platform's own merge costs a GitHub call")
		}
	})
	t.Run("the platform merged and could not record it", func(t *testing.T) {
		t.Parallel()
		e := newConflictEnv()
		task, a := e.opened(t)
		e.onGitHub("api", PullRequestMerge{Merged: true, Commit: "merge-h1", By: "kindevai[bot]", ByPlatform: true, HeadSHA: "h1", Base: "dev"})
		e.webhook(t, a, a.PRNumber, "own")
		e.finishedOnce(t, task.ID, KindMerged)
	})
}

// KIN-611: a cancelled task stays cancelled; the merge is still recorded.
func TestAMergeOnGitHubOfACancelledTaskIsOnlyRecorded(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.opened(t)
	if _, err := e.svc.CancelTask(t.Context(), task.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	e.onGitHub("api", byPerson("h1"))
	e.webhook(t, a, a.PRNumber, "d1")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCancelled {
		t.Fatalf("task %s", tk.State)
	}
	if e.artifact(t, task.ID).Merge != domain.MergeMerged || count(e.audit.kinds(), KindMergedOnGitHub) != 1 ||
		slices.Contains(e.events.kinds(), EventMerged) {
		t.Fatalf("audit %v events %v", e.audit.kinds(), e.events.kinds())
	}
}

// AC (KIN-611): the merge of one repository leaves the round that runs in the other one alone; merging that one too ends
// it and the task.
func TestAMergeOnGitHubLeavesTheRoundOfAnotherRepositoryAlone(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIFailed, Detail: "unit failed"}, "d1")
	e.schedule(t)
	as := e.disp.takeAssigned()
	if len(as) != 1 || as[0].StepKey != "web" {
		t.Fatalf("assigned %+v", as)
	}
	e.disp.take()
	api, web := e.art(t, task.ID, "api"), e.art(t, task.ID, "web")
	e.onGitHub("api", byPerson("h-api"))
	e.webhook(t, api, api.PRNumber, "d2")
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskRunning || ex.StepByKey("web").State == domain.StepSucceeded || len(e.disp.take()) != 0 {
		t.Fatalf("task %s web %s", tk.State, ex.StepByKey("web").State)
	}
	if err := e.svc.StartStep(t.Context(), as[0].StepID, "r1", as[0].Fence); err != nil {
		t.Fatalf("the other round was stopped: %v", err)
	}
	e.onGitHub("web", byPerson("h-web"))
	e.webhook(t, web, web.PRNumber, "d3")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.mergedRepositories() != "" {
		t.Fatalf("task %s, merged by the platform %q", tk.State, e.mergedRepositories())
	}
}

// AC (KIN-611): the round waits for a person's decision: the merge withdraws the question and
// completes the task.
func TestAMergeOnGitHubWithdrawsTheRoundsQuestion(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	e.svc.Decisions = &memDecisions{}
	task, a := e.opened(t)
	if _, err := e.svc.ReopenForRework(t.Context(), task.ID, 1, "rename it"); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	e.disp.takeAssigned()
	if asked := ask(t, e.schedEnv, task.ID, askChoice); asked.WaitReason != domain.WaitDecision {
		t.Fatalf("step %s %s", asked.State, asked.WaitReason)
	}
	e.onGitHub("api", byPerson("h1"))
	e.webhook(t, a, a.PRNumber, "d1")
	e.finishedOnce(t, task.ID, KindMergedOnGitHub)
	got, err := e.svc.Decisions.TaskDecisions(t.Context(), task.ID, 5)
	if err != nil || len(got) != 1 || got[0].State != domain.DecisionCancelled {
		t.Fatalf("decisions %+v %v", got, err)
	}
}

// Review of KIN-611: "everything is merged" counts only when no other step can still publish. While web works, is held for
// its changes report or has its pull request open, the merge of api closes the approvals of api alone; when web is merged
// too, all are closed.
func TestAMergeOnGitHubKeepsTheApprovalsOfTheOtherSteps(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"running", "held", "waits for its merge"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			e := newCIEnv()
			e.gate.set(false)
			e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}}
			e.pool.set("p1", cliRunner("r1", "claude", "codex"))
			task := e.task(t, apiThenWeb())
			e.publishStep(t, task, "api", "h-api")
			if err := e.drain(t); err != nil {
				t.Fatal(err)
			}
			if stage == "waits for its merge" {
				e.publishStep(t, task, "web", "h-web")
				if err := e.drain(t); err != nil {
					t.Fatal(err)
				}
			} else {
				e.schedule(t)
				as := e.disp.takeAssigned()
				if len(as) != 1 || as[0].StepKey != "web" {
					t.Fatalf("assigned %+v", as)
				}
				if err := e.svc.StartStep(t.Context(), as[0].StepID, "r1", as[0].Fence); err != nil {
					t.Fatal(err)
				}
				if stage == "held" {
					if err := e.svc.HoldStep(t.Context(), as[0].StepID, "r1", as[0].Fence, "no changes report"); err != nil {
						t.Fatal(err)
					}
				}
			}
			api := e.art(t, task.ID, "api")
			before, exBefore := e.state(t, task.ID)
			e.onGitHub("api", byPerson("h-api"))
			e.webhook(t, api, api.PRNumber, "d1")
			if !slices.Equal(e.gate.closed, []string{api.StepID + " false"}) {
				t.Fatalf("approvals closed %v", e.gate.closed)
			}
			tk, ex := e.state(t, task.ID)
			if tk.State != before.State || ex.StepByKey("web").State != exBefore.StepByKey("web").State {
				t.Fatalf("task %s -> %s, web %s -> %s", before.State, tk.State, exBefore.StepByKey("web").State, ex.StepByKey("web").State)
			}
			if stage != "waits for its merge" {
				return
			}
			web := e.art(t, task.ID, "web")
			e.onGitHub("web", byPerson("h-web"))
			e.webhook(t, web, web.PRNumber, "d2")
			if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.gate.closed[len(e.gate.closed)-1] != web.StepID+" true" {
				t.Fatalf("task %s, approvals closed %v", tk.State, e.gate.closed)
			}
		})
	}
}

// Review of KIN-611: a CI read that was on its way when the merge was recorded changes nothing: no fix round, no block, no
// waiver on a merged pull request, also while another one keeps the task open.
func TestACIReadInFlightDoesNotReopenAMergedPullRequest(t *testing.T) {
	t.Parallel()
	for name, st := range map[string]CIStatus{
		"red":       {State: domain.CIFailed, Detail: "unit failed"},
		"green":     {State: domain.CIPassed},
		"no checks": {State: domain.CIPending, NoChecks: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, task := togetherEnv(t)
			api := e.art(t, task.ID, "api")
			e.ci.set("h-api", st)
			var once sync.Once
			e.ci.onStatus = func() { // called with the fake's lock held: the merge is recorded without asking it
				once.Do(func() {
					if err := e.svc.recordMergeOnGitHub(t.Context(), api, api.PRNumber, byPerson("h-api")); err != nil {
						t.Error(err)
					}
				})
			}
			e.ciEvent(t, api, "d1")
			tk, ex := e.state(t, task.ID)
			if tk.State != domain.TaskVerifying || ex.State != domain.ExecutionSucceeded || ex.StepByKey("api").CIRound != 0 {
				t.Fatalf("task %s execution %s round %d", tk.State, ex.State, ex.StepByKey("api").CIRound)
			}
			if a := e.art(t, task.ID, "api"); a.Merge != domain.MergeMerged || slices.Contains(e.audit.kinds(), KindCIFixStarted) {
				t.Fatalf("artifact %+v audit %v", a, e.audit.kinds())
			}
		})
	}
}
