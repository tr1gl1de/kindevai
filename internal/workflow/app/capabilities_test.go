package app

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-405 AC1: the plan schema the planner sees lists exactly the protocol's step capabilities.
func TestPlanSchemaListsTheProtocolCapabilities(t *testing.T) {
	t.Parallel()
	var schema struct {
		Defs struct {
			Step struct {
				Properties struct {
					Capabilities struct {
						Items struct {
							Enum []string `json:"enum"`
						} `json:"items"`
					} `json:"capabilities"`
				} `json:"properties"`
			} `json:"step"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(domain.PlanSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Defs.Step.Properties.Capabilities.Items.Enum; !slices.Equal(got, protocol.StepCapabilities()) {
		t.Fatalf("schema enum %v, protocol %v", got, protocol.StepCapabilities())
	}
}

// KIN-405 AC1: a plan with an unknown capability is accepted without it, and the plan records the drop.
func TestSubmitPlanDropsUnknownCapabilitiesWithANote(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep("node-foo", "git"))
	got, err := e.svc.Repo.Task(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := e.svc.Repo.Revision(t.Context(), task.ID, got.PlanRevision)
	if err != nil {
		t.Fatal(err)
	}
	p := rev.Plan()
	if !slices.Equal(p.Steps[0].Capabilities, []string{"git"}) {
		t.Fatalf("capabilities %v", p.Steps[0].Capabilities)
	}
	if want := []domain.DroppedCapability{{Capability: "node-foo", Step: "only"}}; !slices.Equal(p.DroppedCapabilities, want) {
		t.Fatalf("dropped %+v", p.DroppedCapabilities)
	}
}

// storedPlan replaces the task's revision with one written before KIN-405: free-form capabilities, no note.
func (e schedEnv) storedPlan(t *testing.T, p domain.Plan) domain.Task {
	t.Helper()
	task := e.task(t, onlyStep())
	got, err := e.svc.Repo.Task(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := domain.NewPlanRevision(task.ID, got.PlanRevision, p, domain.RiskL1, []string{"api", "web"}, "planner", t0)
	if err != nil {
		t.Fatal(err)
	}
	e.repo.mu.Lock()
	e.repo.revisions[revKey(task.ID, got.PlanRevision)] = rev
	e.repo.mu.Unlock()
	return task
}

// KIN-405 AC2 (regression): a stored step needing "rust" waited forever; placement ignores unknown capabilities.
func TestScheduleIgnoresUnknownCapabilitiesOfAStoredPlan(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.storedPlan(t, onlyStep("rust", "git"))
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"claude", "git"}, DiskHeavyAllowed: true})
	e.schedule(t)
	if _, ex := e.state(t, task.ID); ex.Steps[0].RunnerID != "r1" {
		t.Fatalf("step %+v", ex.Steps[0])
	}
}

// KIN-405 AC5: an old runner that does not report the new tools still gets steps needing none of them.
func TestOldRunnerWithoutTheNewToolsGetsStepsNeedingNone(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep("git"))
	e.pool.set("p1", Candidate{ID: "old", Tools: []string{"claude", "codex", "git", "docker"}, DiskHeavyAllowed: true})
	e.schedule(t)
	if _, ex := e.state(t, task.ID); ex.Steps[0].RunnerID != "old" {
		t.Fatalf("step %+v", ex.Steps[0])
	}
}

// KIN-405 AC4: the wait reason names the tool no runner of the project has.
func TestScheduleWaitReasonNamesTheMissingTool(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep("node", "git"))
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"claude", "git"}, DiskHeavyAllowed: true})
	e.schedule(t)
	got, ex := e.state(t, task.ID)
	want := "waiting for a runner: no runner of this project has node"
	if ex.Steps[0].State != domain.StepWaiting || ex.Steps[0].WaitReason != domain.WaitRunner {
		t.Fatalf("step %+v", ex.Steps[0])
	}
	if got.State != domain.TaskBlocked || got.Reason.Detail != want {
		t.Fatalf("task %s %+v", got.State, got.Reason)
	}
}

// KIN-405 AC7: a step waiting for a tool no runner has is a no_runner blocker naming the tools and the project's
// online runners that lack them.
func TestNoRunnerBlockerNamesTheMissingToolsAndTheRunners(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	reason := domain.Reason{Code: domain.WaitRunner, Detail: domain.NoRunnerWith([]string{"go", "node"})}
	task := domain.Task{ID: "t1", ProjectID: "p1", State: domain.TaskBlocked, PlanRevision: 1, BlockReason: domain.WaitRunner,
		Reason: reason, BlockedFrom: domain.TaskRunning, BlockedAt: now}
	step := BlockedStep{TaskID: "t1", Started: now, Step: domain.Step{ID: "s1", Key: "web", State: domain.StepWaiting,
		WaitReason: domain.WaitRunner}}
	runners := []QueueRunner{
		{ID: "r1", Name: "laptop", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, Tools: []string{"claude", "git", "node"}, OS: "darwin"},
		{ID: "r2", Name: "box", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, Tools: []string{"claude", "git", "go", "node"}},
		{ID: "r3", Name: "old", Availability: RunnerOnline, ProjectIDs: []string{"p1"}}, // reported nothing yet
		{ID: "r4", Name: "away", Availability: RunnerOffline, ProjectIDs: []string{"p1"}},
		{ID: "r5", Name: "other", Availability: RunnerOnline, ProjectIDs: []string{"p2"}},
	}
	b := &TaskBlockers{Service: &Service{Repo: loadRepo{}, Now: func() time.Time { return now }},
		Repo:    &blockerStore{state: BlockerState{Tasks: []domain.Task{task}, Steps: []BlockedStep{step}}},
		Runners: fakeDirectory(runners), Approvals: pendingList(nil)}
	got, err := b.Blockers(t.Context(), []string{"p1"})
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	x := got[0]
	if x.Kind != BlockerNoRunner || !slices.Equal(x.MissingTools, []string{"go", "node"}) {
		t.Fatalf("blocker %s tools %v", x.Kind, x.MissingTools)
	}
	want := []LackingRunner{{ID: "r1", Name: "laptop", Missing: []string{"go"}, OS: "darwin"}, {ID: "r3", Name: "old", Missing: []string{"go", "node"}}}
	if !reflect.DeepEqual(x.LackingRunners, want) {
		t.Fatalf("lacking %+v", x.LackingRunners)
	}

	// Any other runner wait names no tools.
	task.Reason = domain.Reason{Code: domain.WaitRunner, Detail: DetailNoRunner}
	b.Repo = &blockerStore{state: BlockerState{Tasks: []domain.Task{task}, Steps: []BlockedStep{step}}}
	if got, err := b.Blockers(t.Context(), []string{"p1"}); err != nil || len(got) != 1 || got[0].MissingTools != nil || got[0].LackingRunners != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

// Review finding (KIN-405): a pinned step's runner lacks a tool another runner of the project has. The reason names
// that runner, not the project, and the blocker offers the install on it alone.
func TestPinnedStepNamesThePinnedRunnersMissingTool(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep("node"))
	e.schedule(t) // no runner yet: the step waits
	ex, _ := e.repo.RunningExecution(t.Context(), task.ID)
	ex.Steps[0].PinnedRunner = "rp"
	if err := e.repo.SaveExecution(t.Context(), &ex); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", Candidate{ID: "rp", Tools: []string{"git"}, DiskHeavyAllowed: true},
		Candidate{ID: "r2", Tools: []string{"git", "node"}, DiskHeavyAllowed: true})
	e.schedule(t)
	got, _ := e.state(t, task.ID)
	want := "waiting for runner rp: it holds this step's work but lacks node"
	if got.State != domain.TaskBlocked || got.Reason.Detail != want {
		t.Fatalf("task %s %+v", got.State, got.Reason)
	}
	if tools, runner := domain.ToolsMissingFrom(got.Reason); !slices.Equal(tools, []string{"node"}) || runner != "rp" {
		t.Fatalf("ToolsMissingFrom = %v %q", tools, runner)
	}

	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	got.BlockedAt = now
	step := BlockedStep{TaskID: task.ID, Started: now, Step: domain.Step{ID: "s1", Key: "only", State: domain.StepWaiting,
		WaitReason: domain.WaitRunner, PinnedRunner: "rp"}}
	runners := []QueueRunner{
		{ID: "rp", Name: "pinned", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, Tools: []string{"git"}},
		{ID: "r3", Name: "other", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, Tools: []string{"git"}},
	}
	b := &TaskBlockers{Service: &Service{Repo: loadRepo{}, Now: func() time.Time { return now }},
		Repo:    &blockerStore{state: BlockerState{Tasks: []domain.Task{got}, Steps: []BlockedStep{step}}},
		Runners: fakeDirectory(runners), Approvals: pendingList(nil)}
	list, err := b.Blockers(t.Context(), []string{"p1"})
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	x := list[0]
	if x.Kind != BlockerNoRunner || !slices.Equal(x.MissingTools, []string{"node"}) || len(x.LackingRunners) != 1 ||
		x.LackingRunners[0].ID != "rp" {
		t.Fatalf("blocker %s tools %v lacking %+v", x.Kind, x.MissingTools, x.LackingRunners)
	}
}
