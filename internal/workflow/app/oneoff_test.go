package app

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-539: a project's one-off run is a read-only chat assignment with the answer cap, only to a runner that runs chat
// turns, resumed only on the runner and CLI that hold the session.
func TestPlaceOneOffIsAReadOnlyChatAssignment(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	run := OneOffRun{ProjectID: "p1", StepID: "orch-1", Fence: 7, Prompt: "hello"}
	if pl, ok, err := e.svc.PlaceOneOff(t.Context(), run); err != nil || ok || pl.Waiting != domain.ChatWaitNoRunner {
		t.Fatalf("placed without a runner: %+v %v %v", pl, ok, err)
	}
	e.pool.set("p1", oldRunner("old"))
	if _, ok, _ := e.svc.PlaceOneOff(t.Context(), run); ok {
		t.Fatal("a runner without the chat capability took a run that could write")
	}
	e.pool.set("p1", chatRunner("r1"))
	pl, ok, err := e.svc.PlaceOneOff(t.Context(), run)
	if err != nil || !ok || pl.RunnerID != "r1" || pl.Agent != "claude" || pl.Timeout != int64((5*time.Minute).Seconds()) {
		t.Fatalf("%+v %v %v", pl, ok, err)
	}
	as := e.chatAssigned()
	if len(as) != 1 {
		t.Fatalf("assigned %+v", as)
	}
	a := as[0]
	if a.StepID != "orch-1" || a.Fence != 7 || a.Role != RoleChat || a.MaxTokens == 0 || a.TaskID != "" || a.Repository != "api" ||
		len(a.Scope) != 0 || a.TestCommand != "" || a.Resume != "" || a.Prompt != "hello" || a.BypassPermissions {
		t.Fatalf("assignment %+v", a)
	}
	run.Resume, run.ResumeRunner, run.ResumeAgent = "sess", "r1", "claude"
	if _, ok, _ := e.svc.PlaceOneOff(t.Context(), run); !ok {
		t.Fatal("not placed")
	}
	if as := e.chatAssigned(); len(as) != 1 || as[0].Resume != "sess" {
		t.Fatalf("session not resumed on its runner: %+v", as)
	}
	run.ResumeRunner = "elsewhere"
	e.svc.PlaceOneOff(t.Context(), run)
	if as := e.chatAssigned(); len(as) != 1 || as[0].Resume != "" {
		t.Fatalf("session continued on another runner: %+v", as)
	}
}

// KIN-576: a run that nothing could take says why: every runner at its limit, its CLI held, or no CLI for the chat.
func TestPlaceOneOffSaysWhyItWaits(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	run := OneOffRun{ProjectID: "p1", StepID: "orch-1", Fence: 7, Prompt: "hello"}
	want := func(w domain.ChatWait) {
		t.Helper()
		if pl, ok, err := e.svc.PlaceOneOff(t.Context(), run); err != nil || ok || pl.Waiting != w {
			t.Fatalf("%+v %v %v, want %q", pl, ok, err, w)
		}
	}
	busy := chatRunner("r1")
	busy.MaxParallel = 1
	e.pool.set("p1", busy)
	e.task(t, onlyStepAt("src"))
	e.schedule(t) // the task's step takes the only slot
	want(domain.ChatWaitBusy)
	e.pool.set("p1", chatRunner("r2"))
	e.router.set(func(r *fakeRouter) { r.cooling = map[string]time.Time{"r2/claude": t0.Add(time.Hour)} })
	want(domain.ChatWaitCLILimit)
	// One CLI is held, another could answer but its runner is full: that is waiting for the runner, not for the CLI.
	e.pool.set("p1", chatRunner("r2"), busy)
	want(domain.ChatWaitBusy)
	e.router.set(func(r *fakeRouter) {
		r.chains[RoleTaskChat] = []domain.AgentChoice{{Agent: "codex"}, {Agent: "claude"}}
		r.cooling = map[string]time.Time{"r1/codex": t0.Add(time.Hour)}
	})
	both := cliRunner("r1", "codex", "claude")
	both.MaxParallel = 1
	e.pool.set("p1", both)
	want(domain.ChatWaitBusy)
	e.router.set(func(r *fakeRouter) { r.cooling["r1/claude"] = t0.Add(time.Hour) }) // full, but no CLI of it could answer
	want(domain.ChatWaitCLILimit)
	e.svc.Agents = nil
	want(domain.ChatWaitNoAgent)
}

// KIN-539: the orchestrator's revise_plan goes through ReviseRunningPlan with all of its checks, under the actor's rights.
func TestReviseStepsAsKeepsRevisionChecks(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	ctx := t.Context()
	owner := auth.Principal{UserID: "owner"}
	steps := func(extra ...domain.PlanStep) json.RawMessage {
		b, err := json.Marshal(append(onlyStep().Steps, extra...))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if _, err := e.svc.ReviseStepsAs(ctx, owner, e.task.ID, json.RawMessage(`[{"key":"only","bogus":1}]`), "m1", 0); err == nil {
		t.Fatal("an unknown field was accepted")
	}
	// Widening: a scope outside the approved plan is refused and nothing changes.
	wide := domain.PlanStep{Key: "x", Title: "X", Repository: "api", Scope: []string{".github/"}}
	if _, err := e.svc.ReviseStepsAs(ctx, owner, e.task.ID, steps(wide), "m1", 0); err == nil {
		t.Fatal("a widening revision was applied")
	}
	if task, _ := e.state(t, e.task.ID); task.PlanRevision != 1 {
		t.Fatalf("revision %d", task.PlanRevision)
	}
	next := domain.PlanStep{Key: "tests", Title: "Tests", Repository: "api", Scope: []string{"src/x_test.go"}, DependsOn: []string{"only"}}
	rev, err := e.svc.ReviseStepsAs(ctx, owner, e.task.ID, steps(next), "m1", 0)
	if err != nil || rev.Number() != 2 {
		t.Fatalf("%v %v", rev, err)
	}
	// The same call again (an executor retry) adds no third revision.
	if rev, err = e.svc.ReviseStepsAs(ctx, owner, e.task.ID, steps(next), "m1", 0); err != nil || rev.Number() != 2 {
		t.Fatalf("retry: %v %v", rev, err)
	}
	if got, err := e.svc.PlanStepsJSON(ctx, e.task.ID, 1<<20); err != nil || got == "" {
		t.Fatalf("steps json %q %v", got, err)
	}
	if got, _ := e.svc.PlanStepsJSON(ctx, e.task.ID, 5); got != "" {
		t.Fatal("too long steps are left out")
	}
	// A paused task is refused.
	if _, err := e.svc.PauseTaskAs(ctx, owner, e.task.ID); err != nil {
		t.Fatal(err)
	}
	more := domain.PlanStep{Key: "docs", Title: "Docs", Repository: "api", Scope: []string{"src/y_test.go"}, DependsOn: []string{"only"}}
	if _, err := e.svc.ReviseStepsAs(ctx, owner, e.task.ID, steps(next, more), "m2", 0); err == nil {
		t.Fatal("a paused task was revised")
	}
	// A stranger may not.
	if _, err := e.svc.ReviseStepsAs(ctx, auth.Principal{UserID: "zoe"}, e.task.ID, steps(next, more), "m2", 0); err == nil {
		t.Fatal("a stranger revised the plan")
	}
}

// KIN-582: a revision confirmed against revision N does not replace a later one.
func TestReviseStepsAsRefusesAStaleBase(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	owner := auth.Principal{UserID: "owner"}
	steps, err := json.Marshal(append(onlyStep().Steps, domain.PlanStep{Key: "tests", Title: "Tests", Repository: "api",
		Scope: []string{"src/x_test.go"}, DependsOn: []string{"only"}}))
	if err != nil {
		t.Fatal(err)
	}
	if rev, cur, err := e.svc.CurrentSteps(t.Context(), e.task.ID); err != nil || rev != 1 || len(cur) != 1 {
		t.Fatalf("%d %v %v", rev, cur, err)
	}
	if _, err := e.svc.ReviseStepsAs(t.Context(), owner, e.task.ID, steps, "m1", 7); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("stale base: %v", err)
	}
	if rev, err := e.svc.ReviseStepsAs(t.Context(), owner, e.task.ID, steps, "m1", 1); err != nil || rev.Number() != 2 {
		t.Fatalf("%v %v", rev, err)
	}
}
