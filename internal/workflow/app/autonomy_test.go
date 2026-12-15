package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func noChecks() CIStatus { return CIStatus{State: domain.CIPending, NoChecks: true} }

// Acceptance (KIN-291): green CI merges without the Owner when the project's autonomy allows it, the merge is
// recorded with who allowed it and the one notification names it.
func TestAutonomyMergesOnGreenCIAndSaysSo(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	events := &fakeNotifier{}
	e.svc.Notifier = events
	e.gate.autonomy = &Allowance{By: "max", At: t0}
	e.ci.check = PullRequestCheck{Clean: true}
	task, a := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, a, "d1")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || len(e.ci.merged()) != 1 {
		t.Fatalf("task %s merges %v", tk.State, e.ci.merged())
	}
	if !slices.Equal(e.gate.recorded, []string{"merge api h1 max"}) {
		t.Errorf("recorded %v", e.gate.recorded)
	}
	if m, ok := e.auditEntry(KindMerged); !ok || m.Details["approvedBy"] != "autonomy" {
		t.Errorf("audit %+v", m)
	}
	if m := events.of(EventMerged); len(m) != 1 || !slices.Equal(m[0].Auto, []string{"merge"}) {
		t.Errorf("event %+v", m)
	}
}

// Nothing the autonomy allows makes a red, running or (without its own switch) missing CI merge.
func TestAutonomyNeverMergesWithoutAGreenCheck(t *testing.T) {
	t.Parallel()
	for name, st := range map[string]CIStatus{"red": {State: domain.CIFailed}, "running": {State: domain.CIPending},
		"none": noChecks()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCIEnv()
			e.gate.autonomy = &Allowance{By: "max"}
			if name != "none" {
				e.gate.withoutCI = &Allowance{By: "max"} // the "no CI" switch is not a "ignore CI" switch
			}
			e.ci.check = PullRequestCheck{Clean: true}
			e.opened(t)
			e.ci.set("h1", st)
			for range 5 {
				e.reconcile(t)
				e.clock.Add(domain.NoCIMergeAfter)
			}
			if m := e.ci.merged(); len(m) != 0 {
				t.Fatalf("merged %v", m)
			}
		})
	}
}

// A commit status is no check run: GitHub's own view holds the merge, and after a while the Owner is asked.
func TestAutonomyHoldsOnAStatusThatIsNotGreen(t *testing.T) {
	t.Parallel()
	for _, check := range []PullRequestCheck{{NotGreen: true}, {Unknown: true}} {
		holdsAndAsks(t, check)
	}
}

func holdsAndAsks(t *testing.T, check PullRequestCheck) {
	t.Helper()
	e := newCIEnv()
	e.gate.autonomy = &Allowance{By: "max"}
	e.ci.check = check
	task, _ := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.reconcile(t)
	if a := e.artifact(t, task.ID); a.Merge != domain.MergeWaiting {
		t.Fatalf("%+v", a)
	}
	e.clock.Add(domain.NoCIBlockAfter + time.Minute)
	for range 3 { // blocked once, not resumed by the green check run
		e.reconcile(t)
		e.clock.Add(time.Minute)
	}
	tk, _ := e.state(t, task.ID)
	if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI || len(e.ci.merged()) != 0 {
		t.Fatalf("%s %s merges %v", tk.State, tk.BlockReason, e.ci.merged())
	}
}

func TestMergeWithoutCIByTheRepositorysSetting(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	e.gate.autonomy, e.gate.withoutCI = &Allowance{By: "max"}, &Allowance{By: "max"}
	e.ci.check = PullRequestCheck{Clean: true}
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter - time.Minute)
	e.reconcile(t)
	if len(e.ci.merged()) != 0 {
		t.Fatal("merged before CI had the time to appear")
	}
	e.clock.Add(2 * time.Minute)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s", tk.State)
	}
	if !slices.Equal(e.gate.recorded, []string{"merge api h1 max", "merge_without_ci api h1 max"}) {
		t.Errorf("recorded %v", e.gate.recorded)
	}
}

// The switch is for a repository without CI. A pull request that lost its checks (its agent deleted the workflow, a
// commit status is red, GitHub objects) still goes to the Owner.
func TestMergeWithoutCIIsRefusedWhereCIExists(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]PullRequestCheck{
		"the base branch has checks": {Clean: true, HasCI: true},
		"a commit status is red":     {NotGreen: true},
		"GitHub objects":             {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCIEnv()
			e.gate.autonomy, e.gate.withoutCI = &Allowance{By: "max"}, &Allowance{By: "max"}
			e.ci.check = check
			task, _ := e.opened(t)
			e.ci.set("h1", noChecks())
			e.reconcile(t)
			e.clock.Add(domain.NoCIBlockAfter + time.Minute)
			e.reconcile(t)
			tk, _ := e.state(t, task.ID)
			if tk.State != domain.TaskBlocked || len(e.ci.merged()) != 0 {
				t.Fatalf("%s merges %v", tk.State, e.ci.merged())
			}
			if !strings.Contains(tk.Reason.Detail, "but ") {
				t.Errorf("the reason does not say why: %s", tk.Reason.Detail)
			}
		})
	}
}

// The waiver is read again at the merge: withdrawn while the merge waited, it no longer counts.
func TestAWithdrawnWaiverDoesNotMerge(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	e.gate.approved, e.gate.withoutCI = false, &Allowance{By: "max"}
	e.ci.check = PullRequestCheck{Clean: true}
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter)
	e.reconcile(t)
	if a := e.artifact(t, task.ID); !a.CIWaivedByPolicy || a.Merge != domain.MergeWaiting {
		t.Fatalf("waits for the Owner with the waiver: %+v", a)
	}
	e.gate.change(func(g *fakeGate) { g.approved, g.withoutCI = true, nil })
	e.clock.Add(time.Minute)
	e.reconcile(t)
	if a := e.artifact(t, task.ID); a.CIWaivedHead != "" || len(e.ci.merged()) != 0 {
		t.Fatalf("%+v merges %v", a, e.ci.merged())
	}
}

func TestAPauseHoldsMergesUntilItEnds(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	e.gate.autonomy, e.gate.paused = &Allowance{By: "max"}, true
	task, _ := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.reconcile(t)
	if a := e.artifact(t, task.ID); a.Merge != domain.MergeWaiting || len(e.ci.merged()) != 0 {
		t.Fatalf("%+v", a)
	}
	if h, ok := e.auditEntry(KindMergeHeld); !ok || h.Details["reasonCode"] != ReasonAutonomyPaused {
		t.Errorf("audit %+v", h)
	}
	e.gate.change(func(g *fakeGate) { g.paused = false })
	e.clock.Add(time.Minute)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("after the pause: %s", tk.State)
	}
}

// A pause pressed while GitHub is being asked still stops the merge.
func TestAPauseDuringTheChecksStopsTheMerge(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	e.gate.autonomy = &Allowance{By: "max"}
	e.ci.check = PullRequestCheck{Clean: true}
	e.ci.onCheck = func() { e.gate.change(func(g *fakeGate) { g.paused = true }) }
	e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.reconcile(t)
	if m := e.ci.merged(); len(m) != 0 {
		t.Fatalf("merged %v", m)
	}
}

// Neither does a merge go out once CI turned red, a new head was published or the task was cancelled meanwhile (KIN-301).
func TestAChangeDuringTheChecksStopsTheMerge(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, e ciEnv, task domain.Task, a domain.GitArtifact){
		"red CI": func(t *testing.T, e ciEnv, _ domain.Task, a domain.GitArtifact) {
			a.RecordCI(a.HeadSHA, domain.CIFailed, "failed checks: ci", t0)
			if err := e.svc.ChangeSets.SaveArtifact(t.Context(), a); err != nil {
				t.Error(err)
			}
		},
		"new head": func(t *testing.T, e ciEnv, _ domain.Task, a domain.GitArtifact) {
			a.HeadSHA = "h2"
			if err := e.svc.ChangeSets.SaveArtifact(t.Context(), a); err != nil {
				t.Error(err)
			}
		},
		"cancelled task": func(t *testing.T, e ciEnv, task domain.Task, _ domain.GitArtifact) {
			if _, err := e.svc.CancelTask(t.Context(), task.ID, "not needed"); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCIEnv()
			e.gate.autonomy = &Allowance{By: "max"}
			e.ci.check = PullRequestCheck{Clean: true}
			task, _ := e.opened(t)
			e.ci.onCheck = func() { change(t, e, task, e.artifact(t, task.ID)) }
			e.ci.set("h1", CIStatus{State: domain.CIPassed})
			e.reconcile(t)
			if m := e.ci.merged(); len(m) != 0 {
				t.Fatalf("merged %v", m)
			}
		})
	}
}

type fakeStarts struct {
	needs     bool
	decision  StartDecision
	requested int
	started   []string // task/user, in order
}

func (f *fakeStarts) TaskStarted(_ context.Context, t domain.Task, userID string) error {
	f.started = append(f.started, t.ID+"/"+userID)
	return nil
}

func (f *fakeStarts) PlanNeedsOwner(context.Context, domain.Task, domain.PlanRevision) (bool, error) {
	return f.needs, nil
}

func (f *fakeStarts) RequestStart(context.Context, domain.Task, domain.PlanRevision) error {
	f.requested++
	return nil
}

func (f *fakeStarts) AuthorizeStart(context.Context, domain.Task, domain.PlanRevision) (StartDecision, error) {
	return f.decision, nil
}

// The start gate is asked twice: when the plan is accepted and when the READY task starts.
func TestTheStartGateDecidesAgainAtTheStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		decision StartDecision
		want     domain.TaskState
		err      error
	}{
		{StartAllowed, domain.TaskRunning, nil},
		{StartPaused, domain.TaskReady, ErrStartHeld},
		{StartNeedsApproval, domain.TaskAwaitingApproval, ErrStartHeld},
		{"", domain.TaskReady, ErrStartHeld}, // an unknown answer never starts
	} {
		e := newEnv()
		e.svc.Starts = &fakeStarts{decision: c.decision}
		id := e.analyzingTask(t).ID
		if _, err := e.svc.SubmitPlan(t.Context(), id, plan(domain.RiskL2), "planner"); err != nil {
			t.Fatal(err)
		}
		if tk, _ := e.svc.Task(t.Context(), id); tk.State != domain.TaskReady {
			t.Fatalf("an L2 plan nobody has to approve is %s", tk.State)
		}
		if _, err := e.svc.StartExecution(t.Context(), id); !errors.Is(err, c.err) {
			t.Errorf("%q: %v", c.decision, err)
		}
		if tk, _ := e.svc.Task(t.Context(), id); tk.State != c.want {
			t.Errorf("%q: task %s, want %s", c.decision, tk.State, c.want)
		}
	}
}
