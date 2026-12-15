package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// notices keeps the system messages the conflict resolution adds to a task's conversation (KIN-389).
type notices struct {
	DiscussionRepository
	mu   sync.Mutex
	msgs []domain.DiscussionMessage
}

func (n *notices) CreateMessage(_ context.Context, m *domain.DiscussionMessage) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.msgs = append(n.msgs, *m)
	return nil
}

func (n *notices) codes() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, m := range n.msgs {
		out = append(out, m.Notice)
	}
	return out
}

type conflictEnv struct {
	ciEnv
	notes  *notices
	events *fakeNotifier
}

func newConflictEnv() conflictEnv {
	e := conflictEnv{ciEnv: ownedCIEnv(), notes: &notices{}, events: &fakeNotifier{}}
	e.svc.Discussion, e.svc.Notifier = e.notes, e.events
	return e
}

var notMergeable = messaging.Permanent(fmt.Errorf("%w: 405", ErrNotMergeable))

// conflicting takes a one-step task to VERIFYING with green CI on h1 while GitHub refuses the merge as conflicting.
func (e conflictEnv) conflicting(t *testing.T) (domain.Task, domain.GitArtifact) {
	t.Helper()
	task, a := e.opened(t)
	e.ci.mu.Lock()
	e.ci.mergeErr, e.ci.check = notMergeable, PullRequestCheck{Conflict: true}
	e.ci.mu.Unlock()
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	return task, a
}

// resolveRound runs a resolution round's merging implementation on r1: the runner reports the conflicts, then the
// merge's outcome. It returns the assignment.
func (e conflictEnv) resolveRound(t *testing.T, task domain.Task, conflicts []domain.ConflictFile, into string, unresolved []string) Assignment {
	t.Helper()
	e.schedule(t)
	as := e.disp.takeAssigned()
	if len(as) != 1 || !as[0].Merge || as[0].Role != domain.StepRoleImplementer || as[0].BranchHead == "" ||
		as[0].Timeout != domain.ConflictTimeout || !strings.Contains(as[0].Prompt, "conflict resolution round") {
		t.Fatalf("resolution assignment %+v", as)
	}
	ctx := t.Context()
	a := as[0]
	if err := e.svc.StartStep(ctx, a.StepID, "r1", a.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordConflicts(ctx, a.StepID, "r1", a.Fence, conflicts, len(conflicts)); err != nil {
		t.Fatal(err)
	}
	if _, ex := e.state(t, task.ID); !ex.Steps[0].Resolving {
		return a // stopped on the report
	}
	if err := e.svc.RecordAgentReport(ctx, a.StepID, "r1", a.Fence, domain.AgentReport{Result: `{"summary":"kept both login checks"}`}); err != nil {
		t.Fatal(err)
	}
	base := "dev2"
	if into == "" {
		base = "h1"
	}
	if err := e.svc.RecordChanges(ctx, a.StepID, "r1", a.Fence, domain.WorkChanges{BaseSHA: base, HeadSHA: "m1",
		Files: []string{"src/a.go"}, Total: 1, MergedInto: into, Unresolved: unresolved}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompleteStep(ctx, a.StepID, "r1", a.Fence); err != nil {
		t.Fatal(err)
	}
	return a
}

// reviewAndPublish runs the review (approve) and the push of head after a resolution.
func (e conflictEnv) reviewAndPublish(t *testing.T, task domain.Task, a domain.GitArtifact, head string) {
	t.Helper()
	e.schedule(t)
	rv := e.disp.takeAssigned()
	if len(rv) != 1 || rv[0].Role != domain.StepRoleReviewer || rv[0].DiffBase != "dev2" || rv[0].DiffHead != head {
		t.Fatalf("review %+v", rv)
	}
	runAssigned(t, e.schedEnv, task.ID, "only", "r1", approve, nil, domain.WorkChanges{BaseSHA: "dev2", HeadSHA: head})
	e.schedule(t)
	pub := e.disp.takeAssigned()
	if len(pub) != 1 || pub[0].DiffHead != head {
		t.Fatalf("publish %+v", pub)
	}
	if err := e.push(t, pub[0], domain.Push{Repository: "api", Branch: a.Branch, HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
}

var oneConflict = []domain.ConflictFile{{Path: "src/a.go", Lines: 14}}

// Acceptance (KIN-389): GitHub refuses the merge of a conflicting pull request (405); instead of blocking the task,
// the agent merges dev into the branch in a resolution round, its tests and the review check it, it is pushed as a
// fast-forward, CI runs again and the normal merge gate merges it. The conversation and the task's audience are told.
func TestAConflictFoundAtTheMergeIsResolvedByTheAgentAndMerged(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskRunning || ex.State != domain.ExecutionRunning || ex.Steps[0].ConflictRound != 1 {
		t.Fatalf("task %s execution %s round %d audit %v reason %q", tk.State, ex.State, ex.Steps[0].ConflictRound, e.audit.kinds(), tk.Reason.Detail)
	}
	if !slices.Contains(e.audit.kinds(), KindConflictFound) {
		t.Fatalf("audit %v", e.audit.kinds())
	}
	e.resolveRound(t, task, oneConflict, "dev2", nil)
	e.ci.mu.Lock()
	e.ci.mergeErr, e.ci.check = nil, PullRequestCheck{}
	e.ci.mu.Unlock()
	e.reviewAndPublish(t, task, a, "m1")
	got := e.artifact(t, task.ID)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskVerifying || got.HeadSHA != "m1" || got.PRNumber != a.PRNumber {
		t.Fatalf("after the resolution: %s %+v", tk.State, got)
	}
	if !slices.Contains(e.audit.kinds(), KindConflictResolved) || !slices.Contains(e.notes.codes(), domain.NoticeConflictResolved) ||
		!slices.Contains(e.events.kinds(), EventConflictResolved) {
		t.Fatalf("audit %v notices %v events %v", e.audit.kinds(), e.notes.codes(), e.events.kinds())
	}
	n := e.notes.msgs[0]
	if n.Details["files"] != "src/a.go" || n.Details["summary"] != "kept both login checks" || n.Details["tests"] != "" && n.Details["tests"] != domain.TestsNotConfigured {
		t.Fatalf("notice %+v", n.Details)
	}
	e.ci.set("m1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, got, "d2")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s", tk.State)
	}
	if m := e.ci.merged(); len(m) != 2 || m[1].HeadSHA != "m1" {
		t.Fatalf("merges %+v", m)
	}
	if len(e.gate.asked) == 0 || e.gate.asked[0].Resolution.Round != 1 || e.gate.asked[0].Files[0] != "src/a.go" {
		t.Fatalf("the gate was asked %+v", e.gate.asked)
	}
}

// Acceptance (KIN-389): a resolution the task's autonomy does not cover waits for the Owner's approval: the merge is
// held with that reason, and goes through once approved.
func TestAResolutionWaitsForTheOwnersApproval(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	e.resolveRound(t, task, oneConflict, "dev2", nil)
	e.ci.mu.Lock()
	e.ci.mergeErr, e.ci.check = nil, PullRequestCheck{}
	e.ci.mu.Unlock()
	e.gate.change(func(g *fakeGate) { g.holdResolutions = true })
	e.reviewAndPublish(t, task, a, "m1")
	e.ci.set("m1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, e.artifact(t, task.ID), "d2")
	got := e.artifact(t, task.ID)
	if got.Merge != domain.MergeWaiting || !strings.Contains(got.MergeError, "Owner's approval") || len(e.ci.merged()) != 1 {
		t.Fatalf("artifact %+v merges %d", got, len(e.ci.merged()))
	}
	e.gate.change(func(g *fakeGate) { g.holdResolutions = false })
	e.ciEvent(t, got, "d3")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s", tk.State)
	}
}

// Acceptance (KIN-389): a conflict in a protected file stops at once: the runner is told to stop, the pull request is
// unchanged, the task is BLOCKED with a plain explanation and both options; Retry merge lets the agent resolve it
// beyond its limits.
func TestAConflictOutsideTheLimitsAsksAPerson(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	as := e.resolveRound(t, task, []domain.ConflictFile{{Path: ".github/workflows/ci.yml", Lines: 3}}, "", nil)
	tk, ex := e.state(t, task.ID)
	got := e.artifact(t, task.ID)
	if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI || !strings.Contains(tk.Reason.Detail, "Retry merge") ||
		!strings.Contains(tk.Reason.Detail, "protected, generated or binary") || strings.Contains(tk.Reason.Detail, ".github") || ex.Steps[0].ConflictStop != domain.ConflictStopProtected ||
		got.HeadSHA != "h1" || got.Merge != domain.MergeFailed {
		t.Fatalf("task %s %s %q step stop %q artifact %+v", tk.State, tk.BlockReason, tk.Reason.Detail, ex.Steps[0].ConflictStop, got)
	}
	if cmds := e.disp.take(); !slices.ContainsFunc(cmds, func(c string) bool {
		return strings.Contains(c, as.StepID) && strings.HasSuffix(c, CancelReasonConflictStopped)
	}) {
		t.Fatalf("cancels %v", cmds)
	}
	if !slices.Contains(e.notes.codes(), domain.NoticeConflictStopped) || !slices.Contains(e.events.kinds(), EventConflictStopped) {
		t.Fatalf("notices %v events %v", e.notes.codes(), e.events.kinds())
	}
	if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
		arts, _ := e.svc.TaskChangeSet(t.Context(), task.ID)
		_, ex := e.state(t, task.ID)
		t.Fatalf("%v: %+v exec %s rev %d", err, arts, ex.ID, ex.PlanRevision)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	if _, ex := e.state(t, task.ID); !ex.Steps[0].Resolving || !ex.Steps[0].ConflictBeyond || ex.Steps[0].ConflictRound != 2 {
		t.Fatalf("after retry: %+v", ex.Steps[0])
	}
	e.resolveRound(t, task, []domain.ConflictFile{{Path: ".github/workflows/ci.yml", Lines: 3}}, "dev2", nil)
	if _, ex := e.state(t, task.ID); ex.Steps[0].Phase != domain.PhaseReview {
		t.Fatalf("the allowed round stopped again: %+v", ex.Steps[0])
	}
}

// Acceptance (KIN-389): conflicts left unresolved fail the attempt with what is left; after the attempts the round
// stops and asks a person; the published work is untouched.
func TestAFailedResolutionIsRetriedThenStops(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	e.resolveRound(t, task, oneConflict, "", []string{"src/a.go"})
	if tk, ex := e.state(t, task.ID); tk.State != domain.TaskRunning || !ex.Steps[0].Resolving {
		t.Fatalf("after one failure: %s %+v", tk.State, ex.Steps[0])
	}
	retry := e.resolveRound(t, task, oneConflict, "", []string{"src/a.go"})
	if !strings.Contains(retry.Prompt, "the conflicts are not resolved in src/a.go") {
		t.Fatalf("the retry is not told what is left: %q", retry.Prompt)
	}
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskBlocked || ex.Steps[0].ConflictStop != domain.ConflictStopFailed || e.artifact(t, task.ID).HeadSHA != "h1" ||
		!strings.Contains(tk.Reason.Detail, "still unresolved") || strings.Contains(tk.Reason.Detail, "src/a.go") {
		t.Fatalf("task %s %q stop %q", tk.State, tk.Reason.Detail, ex.Steps[0].ConflictStop)
	}
}

// Acceptance (KIN-389): dev moving (another task merged the same file) queues one conflict check per open pull
// request into it; GitHub still computing is retried by the outbox, a conflict starts a resolution round.
func TestDevMovingChecksOpenPullRequestsForConflicts(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.opened(t)
	e.gate.set(false) // the merge waits for the Owner: CI is green, nothing merges yet
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, a, "d1")
	if err := e.svc.IntegrationMoved(t.Context(), "api", "main", "x", "push0"); err != nil || slices.Contains(e.topics(), TopicConflictCheck) {
		t.Fatalf("a push to another branch: %v %v", err, e.topics())
	}
	if err := e.svc.IntegrationMoved(t.Context(), "api", "dev", "dev2", "push1"); err != nil {
		t.Fatal(err)
	}
	e.ci.mu.Lock()
	e.ci.check = PullRequestCheck{Unknown: true}
	e.ci.mu.Unlock()
	if err := e.drain(t); !messaging.IsNotReady(err) {
		t.Fatalf("unknown mergeability: %v", err)
	}
	e.ci.mu.Lock()
	e.ci.check = PullRequestCheck{Conflict: true}
	e.ci.mu.Unlock()
	for _, m := range e.out.msgs {
		if m.Topic == TopicConflictCheck {
			delete(e.done, m.Key) // the outbox's retry
		}
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	if tk, ex := e.state(t, task.ID); tk.State != domain.TaskRunning || !ex.Steps[0].Resolving {
		t.Fatalf("task %s step %+v", tk.State, ex.Steps[0])
	}
}

// Acceptance (KIN-389): after MaxConflictRounds rounds a new conflict asks a person instead of a fourth round.
func TestConflictRoundsAreBoundedPerStep(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	for i := range domain.MaxConflictRounds {
		e.ciEvent(t, e.artifact(t, task.ID), fmt.Sprintf("d%d", i))
		e.resolveRound(t, task, oneConflict, "dev2", nil)
		e.schedule(t)
		e.disp.takeAssigned()
		runAssigned(t, e.schedEnv, task.ID, "only", "r1", approve, nil, domain.WorkChanges{BaseSHA: "dev2", HeadSHA: "m1"})
		e.schedule(t)
		pub := e.disp.takeAssigned()
		if err := e.push(t, pub[0], domain.Push{Repository: "api", Branch: a.Branch, HeadSHA: "m1"}); err != nil {
			t.Fatal(err)
		}
		if err := e.drain(t); err != nil {
			t.Fatal(err)
		}
		e.ci.set("m1", CIStatus{State: domain.CIPassed})
	}
	e.ciEvent(t, e.artifact(t, task.ID), "last")
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskBlocked || ex.Steps[0].ConflictStop != domain.ConflictStopRounds || ex.Steps[0].ConflictRound != domain.MaxConflictRounds {
		t.Fatalf("task %s step %+v", tk.State, ex.Steps[0])
	}
}

// KIN-389: a runner that predates conflict resolution is never sent one: the round waits for a runner that merges.
func TestAResolutionWaitsForARunnerThatMerges(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	old := cliRunner("r1", "claude", "codex")
	old.Merges = false
	e.pool.set("p1", old)
	e.schedule(t)
	if as := e.disp.takeAssigned(); len(as) != 0 {
		t.Fatalf("an old runner got %+v", as)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	if as := e.disp.takeAssigned(); len(as) != 1 || !as[0].Merge {
		t.Fatalf("assignments %+v", as)
	}
	_ = task
}

// KIN-389 (review): a CI fix round after a resolution does not hide the resolution from the merge gate: the merge
// still waits for the Owner's approval of it.
func TestACIFixAfterAResolutionStillNeedsItsApproval(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	e.resolveRound(t, task, oneConflict, "dev2", nil)
	e.ci.mu.Lock()
	e.ci.mergeErr, e.ci.check = nil, PullRequestCheck{}
	e.ci.mu.Unlock()
	e.gate.change(func(g *fakeGate) { g.holdResolutions = true })
	e.reviewAndPublish(t, task, a, "m1")
	e.ci.set("m1", CIStatus{State: domain.CIFailed, Detail: "test (failure)"})
	e.ciEvent(t, e.artifact(t, task.ID), "red")
	fixed := domain.WorkChanges{BaseSHA: "dev2", HeadSHA: "m2", Files: []string{"src/a.go"}, Total: 1}
	for _, answer := range []string{`{"summary":"fixed"}`, approve} {
		e.schedule(t)
		e.disp.takeAssigned()
		runAssigned(t, e.schedEnv, task.ID, "only", "r1", answer, nil, fixed)
	}
	e.schedule(t)
	pub := e.disp.takeAssigned()
	if err := e.push(t, pub[0], domain.Push{Repository: "api", Branch: a.Branch, HeadSHA: "m2"}); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	e.ci.set("m2", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, e.artifact(t, task.ID), "green")
	got := e.artifact(t, task.ID)
	if got.Merge != domain.MergeWaiting || !strings.Contains(got.MergeError, "Owner's approval") || len(e.ci.merged()) != 1 {
		t.Fatalf("artifact %+v merges %d", got, len(e.ci.merged()))
	}
}
