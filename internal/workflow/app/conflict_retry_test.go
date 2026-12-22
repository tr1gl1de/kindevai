package app

import (
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var lockConflict = []domain.ConflictFile{{Path: "go.sum", Lines: 3}}

// stopped takes a one-step task to BLOCKED on a resolution round the agent stopped on.
func (e conflictEnv) stopped(t *testing.T) (domain.Task, domain.GitArtifact) {
	t.Helper()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	e.resolveRound(t, task, lockConflict, "dev2", nil)
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	a = e.artifact(t, task.ID)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskBlocked || a.MergeCause != domain.CauseConflict {
		t.Fatalf("task %s artifact %+v", tk.State, a)
	}
	return task, a
}

// agentOnRetry is what the server says about the task's refused pull requests.
func (e ciEnv) agentOnRetry(t *testing.T, taskID string) bool {
	t.Helper()
	d, err := e.svc.TaskDetail(t.Context(), owner, taskID)
	if err != nil {
		t.Fatal(err)
	}
	return len(d.AgentOnRetry) > 0
}

func (e ciEnv) retry(t *testing.T, taskID string) {
	t.Helper()
	if _, err := e.svc.RetryMergeAs(t.Context(), owner, taskID); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
}

// KIN-528: "let the agent resolve it" starts the agent whatever holds the merge itself: a closed gate, CI that is
// pending or red. A CI result never takes the person's leave away first.
func TestRetryOfAStoppedConflictStartsTheAgent(t *testing.T) {
	t.Parallel()
	for name, hold := range map[string]func(conflictEnv){
		"gate closed": func(e conflictEnv) { e.gate.set(false) },
		"CI pending":  func(e conflictEnv) { e.ci.set("h1", CIStatus{State: domain.CIPending}) },
		"CI red":      func(e conflictEnv) { e.ci.set("h1", CIStatus{State: domain.CIFailed, Detail: "test (failure)"}) },
		"CI green":    func(conflictEnv) {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConflictEnv()
			task, _ := e.stopped(t)
			hold(e)
			if !e.agentOnRetry(t, task.ID) {
				t.Fatal("the server does not offer the agent")
			}
			e.retry(t, task.ID)
			tk, ex := e.state(t, task.ID)
			if s := ex.Steps[0]; tk.State != domain.TaskRunning || !s.Resolving || !s.ConflictBeyond {
				t.Fatalf("task %s step %+v", tk.State, s)
			}
		})
	}
}

// KIN-528: while the agent may not start, the retry is a plain one and the conflict stays on the screen.
func TestRetryOfAStoppedConflictKeepsItVisibleWhenTheAgentMayNotStart(t *testing.T) {
	t.Parallel()
	for name, hold := range map[string]func(*testing.T, conflictEnv, domain.Task){
		"autonomy paused": func(_ *testing.T, e conflictEnv, _ domain.Task) {
			e.gate.change(func(g *fakeGate) { g.paused = true })
		},
		"task paused": func(t *testing.T, e conflictEnv, task domain.Task) {
			if _, err := e.repo.SetTaskPaused(t.Context(), task.ID, true, "owner", time.Now()); err != nil {
				t.Fatal(err)
			}
		},
		"no rounds left": func(t *testing.T, e conflictEnv, task domain.Task) {
			_, ex := e.state(t, task.ID)
			ex.Steps[0].ConflictRound, ex.Steps[0].ConflictStop = domain.MaxConflictRounds, ""
			if err := e.repo.SaveExecution(t.Context(), &ex); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConflictEnv()
			task, _ := e.stopped(t)
			hold(t, e, task)
			if e.agentOnRetry(t, task.ID) {
				t.Fatal("the server offers the agent")
			}
			e.retry(t, task.ID)
			tk, ex := e.state(t, task.ID)
			a := e.artifact(t, task.ID)
			if tk.State != domain.TaskBlocked || ex.Steps[0].Resolving || a.MergeCause != domain.CauseConflict {
				t.Fatalf("task %s step %+v artifact %+v", tk.State, ex.Steps[0], a)
			}
		})
	}
}

// KIN-528: a conflict the person resolved on GitHub is no reason to keep the refusal.
func TestRetryOfAStoppedConflictThatIsGoneGoesOnToTheMerge(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, _ := e.stopped(t)
	e.gate.change(func(g *fakeGate) { g.paused = true })
	e.ci.mu.Lock()
	e.ci.mergeErr, e.ci.check = nil, PullRequestCheck{Clean: true}
	e.ci.mu.Unlock()
	e.retry(t, task.ID)
	if a := e.artifact(t, task.ID); a.Merge == domain.MergeFailed {
		t.Fatalf("still refused: %+v", a)
	}
}

// KIN-528: the conflict check is delivered before any CI check of the same retry.
func TestRetryOrdersTheConflictCheckBeforeTheCIChecks(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, _ := e.stopped(t)
	e.out.mu.Lock()
	seen := len(e.out.msgs)
	e.out.mu.Unlock()
	if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	e.out.mu.Lock()
	queued := slices.Clone(e.out.msgs[seen:])
	e.out.mu.Unlock()
	queued = slices.DeleteFunc(queued, func(m messaging.Message) bool { return m.Adapter != "github" })
	if len(queued) != 2 || queued[0].Topic != TopicConflictCheck || queued[1].Topic != TopicCICheck ||
		queued[0].OrderingKey == "" || queued[0].OrderingKey != queued[1].OrderingKey {
		t.Fatalf("queued %+v", queued)
	}
}

// KIN-528: another repository that holds the merge does not hold the agent.
func TestAnotherRepositoryDoesNotHoldTheAgent(t *testing.T) {
	t.Parallel()
	ci, task := togetherEnv(t)
	e := conflictEnv{ciEnv: ci}
	e.ci.checks = map[string]PullRequestCheck{"web": {Conflict: true}, "api": {Clean: true}}
	e.bothGreen(t, task, "d1")
	e.resolveRound(t, task, lockConflict, "dev2", nil)
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	api := e.art(t, task.ID, "api")
	e.ci.set(api.HeadSHA, CIStatus{State: domain.CIFailed, Detail: "test (failure)"})
	if !e.agentOnRetry(t, task.ID) {
		t.Fatal("the server does not offer the agent")
	}
	e.retry(t, task.ID)
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskRunning || !ex.StepByKey("web").Resolving || ex.StepByKey("api").Resolving {
		t.Fatalf("task %s web %+v api %+v", tk.State, ex.StepByKey("web"), ex.StepByKey("api"))
	}
}

// KIN-528: what GitHub says about a refused merge's pull request may show that it is closed or retargeted: no agent
// starts for it, however its mergeability looks.
func TestARefusedMergeOfAClosedPullRequestStartsNoAgent(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		check PullRequestCheck
		want  domain.MergeCause
	}{
		"closed, conflicting":     {PullRequestCheck{Closed: true, Conflict: true}, domain.CauseClosed},
		"closed, unknown":         {PullRequestCheck{Closed: true, Unknown: true}, domain.CauseClosed},
		"retargeted, conflicting": {PullRequestCheck{BaseChanged: true, Conflict: true}, domain.CauseBaseChanged},
		"retargeted, unknown":     {PullRequestCheck{BaseChanged: true, Unknown: true}, domain.CauseBaseChanged},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newConflictEnv()
			task, a := e.opened(t)
			e.ci.mergeErr, e.ci.check = notMergeable, tc.check
			e.ci.set("h1", CIStatus{State: domain.CIPassed})
			e.ciEvent(t, a, "d1")
			tk, ex := e.state(t, task.ID)
			if got := e.artifact(t, task.ID); tk.State != domain.TaskBlocked || ex.Steps[0].Resolving || got.MergeCause != tc.want {
				t.Fatalf("task %s resolving %v cause %q", tk.State, ex.Steps[0].Resolving, got.MergeCause)
			}
		})
	}
}

// KIN-528: a conflict check that finds the App without rights blocks the task like any other read.
func TestAConflictCheckWithoutRightsBlocksTheTask(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, _ := e.opened(t)
	e.ci.checkErrs = map[string]error{"api": noRights()}
	if err := e.svc.IntegrationMoved(t.Context(), "api", "dev", "dev2", "push1"); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	tk, _ := e.state(t, task.ID)
	if got := e.artifact(t, task.ID); tk.State != domain.TaskBlocked || got.MergeCause != domain.CausePermission {
		t.Fatalf("task %s cause %q", tk.State, got.MergeCause)
	}
}
