package app

import (
	"testing"
	"time"
)

// KIN-539: a project's one-off run is a read-only chat assignment with the answer cap, only to a runner that runs chat
// turns, resumed only on the runner and CLI that hold the session.
func TestPlaceOneOffIsAReadOnlyChatAssignment(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	run := OneOffRun{ProjectID: "p1", StepID: "orch-1", Fence: 7, Prompt: "hello"}
	if _, ok, err := e.svc.PlaceOneOff(t.Context(), run); err != nil || ok {
		t.Fatalf("placed without a runner: %v %v", ok, err)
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
