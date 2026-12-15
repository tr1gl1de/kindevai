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

// outputLog is the attempt log: one attempt's output.
type outputLog struct{ out map[string]string } // step/fence → output

func (l outputLog) AttemptEvents(_ context.Context, stepID string, fence, after int64, _ int) ([]AttemptEvent, error) {
	if after > 0 {
		return nil, nil
	}
	data := l.out[stepID]
	if data == "" {
		return nil, nil
	}
	return []AttemptEvent{{Seq: 1, Kind: "execution.output", Stream: "stdout", Data: data}}, nil
}

func (outputLog) AttemptWorkspace(context.Context, string, int64) (AttemptWorkspace, error) {
	return AttemptWorkspace{}, nil
}

func chatRunner(id string) Candidate { return cliRunner(id, "claude") }

func oldRunner(id string) Candidate {
	c := cliRunner(id, "claude")
	c.Chats = false
	return c
}

// askChat asks a question on a new task and returns the task and its turn.
func (e chatEnv) askChat(t *testing.T, text string) (domain.Task, domain.ChatTurn) {
	t.Helper()
	task := e.task(t, onlyStep())
	got, err := e.svc.AskTaskChat(t.Context(), chatMember, task.ID, text, "")
	if err != nil {
		t.Fatal(err)
	}
	return task, got.Turn
}

func (e chatEnv) turn(t *testing.T, id string) domain.ChatTurn {
	t.Helper()
	c, err := e.chat.ChatTurn(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e chatEnv) answers(taskID string) []domain.ChatMessage {
	e.chat.mu.Lock()
	defer e.chat.mu.Unlock()
	var out []domain.ChatMessage
	for _, m := range e.chat.msgs {
		if m.TaskID == taskID && m.Role == domain.RoleAssistant {
			out = append(out, m)
		}
	}
	return out
}

// chatAssigned returns the chat turn assignments the dispatcher got since the last call.
func (e chatEnv) chatAssigned() []Assignment {
	return slices.DeleteFunc(e.disp.takeAssigned(), func(a Assignment) bool { return a.Role != RoleChat })
}

// KIN-419 AC: the scheduler routes a QUEUED turn to a runner of the project with the chat's CLI: an execution.assign
// of role chat under the turn's own step id and token, with the per-answer cap; the turn is RUNNING there.
func TestChatTurnIsAssignedWithTheAnswerCap(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task, turn := e.askChat(t, "Why the new table?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	as := e.chatAssigned()
	if len(as) != 1 {
		t.Fatalf("assigned %+v", as)
	}
	a := as[0]
	if a.StepID != domain.ChatStepPrefix+turn.ID || a.Fence != domain.ChatFence || a.TaskID != task.ID || a.Agent != "claude" ||
		a.Role != RoleChat || a.MaxTokens != 200_000 || a.Timeout != 5*time.Minute || a.Repository != "api" ||
		len(a.Scope) != 0 || a.TestCommand != "" || a.Resume != "" || !strings.Contains(a.Prompt, "Why the new table?") {
		t.Fatalf("assignment %+v", a)
	}
	c := e.turn(t, turn.ID)
	if c.State != domain.ChatRunning || c.RunnerID != "r1" || c.Agent != "claude" || c.Fence != domain.ChatFence {
		t.Fatalf("turn %+v", c)
	}
	e.schedule(t)
	if as := e.chatAssigned(); len(as) != 0 {
		t.Fatalf("assigned twice: %+v", as)
	}
}

// KIN-419 must-have (b): a runner that did not advertise execution.assign.chat never gets a chat turn (it would run it
// as an ordinary attempt that may write, without the cap): the turn stays QUEUED and says why.
func TestChatTurnNeverGoesToARunnerWithoutTheCapability(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task, turn := e.askChat(t, "Why?")
	e.pool.set("p1", oldRunner("r1"))
	e.schedule(t)
	if as := e.chatAssigned(); len(as) != 0 {
		t.Fatalf("an old runner got %+v", as)
	}
	if c := e.turn(t, turn.ID); c.State != domain.ChatQueued {
		t.Fatalf("turn %+v", c)
	}
	th, err := e.svc.TaskChat(t.Context(), chatOwner, task.ID)
	if err != nil || th.Wait != domain.ChatWaitNoRunner || th.WaitDetail != DetailNoChatRunner {
		t.Fatalf("wait %q %q %v", th.Wait, th.WaitDetail, err)
	}
	e.pool.set("p1", oldRunner("r1"), chatRunner("r2"))
	e.schedule(t)
	if as := e.chatAssigned(); len(as) != 1 || e.turn(t, turn.ID).RunnerID != "r2" {
		t.Fatalf("assigned %+v", as)
	}
}

// KIN-419 AC: limits and cool-downs are respected; a turn waits QUEUED while every runner is busy or cooling.
func TestChatTurnWaitsForABusyOrCoolingRunner(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	_, turn := e.askChat(t, "Why?")
	e.router.set(func(r *fakeRouter) { r.cooling = map[string]time.Time{"r1/claude": t0.Add(time.Hour)} })
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	if c := e.turn(t, turn.ID); c.State != domain.ChatQueued {
		t.Fatalf("cooling: %+v", c)
	}
	e.router.set(func(r *fakeRouter) { r.cooling = nil })
	busy := chatRunner("r1")
	busy.MaxParallel = 3
	e.pool.set("p1", busy)
	_, other := e.askChat(t, "And this?")
	e.schedule(t) // the two tasks' steps take two of r1's three slots, one of the two turns the last
	running := 0
	for _, id := range []string{turn.ID, other.ID} {
		if e.turn(t, id).State == domain.ChatRunning {
			running++
		}
	}
	if running != 1 {
		t.Fatalf("%d turns running on a runner with one slot left", running)
	}
}

// KIN-419 must-have (a) and AC: the answer is stored once, only while the turn is RUNNING with the assignment's
// token; it creates no step and changes no plan.
func TestChatAnswerIsStoredOnceUnderItsFence(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	task, turn := e.askChat(t, "Why?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	step := domain.ChatStepPrefix + turn.ID
	before, _ := e.state(t, task.ID)
	if err := e.svc.RecordChatReport(ctx, step, "r1", domain.ChatFence+1, domain.AgentReport{Result: "other fence"}); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("another fence's report: %v", err)
	}
	if err := e.svc.CompleteChatAttempt(ctx, step, "r1", domain.ChatFence+1); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("another fence's completion: %v", err)
	}
	if err := e.svc.CompleteChatAttempt(ctx, step, "r2", domain.ChatFence); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("another runner's completion: %v", err)
	}
	if got := e.answers(task.ID); len(got) != 0 {
		t.Fatalf("stale answers stored: %+v", got)
	}
	e.clock.Add(30 * time.Second)
	rep := domain.AgentReport{Model: "opus", Result: "Because of the cache.", Usage: domain.AgentUsage{InputTokens: 10, OutputTokens: 5}}
	if err := e.svc.RecordChatReport(ctx, step, "r1", domain.ChatFence, rep); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompleteChatAttempt(ctx, step, "r1", domain.ChatFence); err != nil {
		t.Fatal(err)
	}
	got := e.answers(task.ID)
	if len(got) != 1 || got[0].Text != "Because of the cache." || got[0].TurnID != turn.ID || got[0].Agent != "claude" ||
		got[0].Model != "opus" || got[0].Usage.OutputTokens != 5 || got[0].Work != 30*time.Second {
		t.Fatalf("answers %+v", got)
	}
	if c := e.turn(t, turn.ID); c.State != domain.ChatAnswered {
		t.Fatalf("turn %+v", c)
	}
	if a := e.audit.last(KindTaskChatAnswered); a.Details["turn"] != turn.ID || a.Details["outputTokens"] != "5" {
		t.Fatalf("audit %+v", a)
	}
	// A repeated delivery is stale and stores nothing twice.
	if err := e.svc.CompleteChatAttempt(ctx, step, "r1", domain.ChatFence); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("repeat: %v", err)
	}
	if got := e.answers(task.ID); len(got) != 1 {
		t.Fatalf("answers %+v", got)
	}
	// Never creates steps or changes the plan.
	after, ex := e.state(t, task.ID)
	if after.Version != before.Version || after.PlanRevision != before.PlanRevision || len(ex.Steps) != 1 {
		t.Fatalf("task changed: %+v → %+v, steps %+v", before, after, ex.Steps)
	}
}

// KIN-419 must-have (a): cancelling a RUNNING turn stops its CLI; its late answer with the old token is dropped, the
// turn stays CANCELLED and no answer is stored.
func TestLateAnswerAfterCancelIsDropped(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	task, turn := e.askChat(t, "Why?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	e.disp.take()
	m, _ := e.chat.ChatMessage(ctx, turn.MessageID)
	if _, err := e.svc.CancelTaskChat(ctx, chatMember, task.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	step := domain.ChatStepPrefix + turn.ID
	if cmds := e.disp.take(); !slices.Contains(cmds, "cancel r1 "+step+"/1 cancelled") {
		t.Fatalf("commands %v", cmds)
	}
	if err := e.svc.RecordChatReport(ctx, step, "r1", domain.ChatFence, domain.AgentReport{Result: "late"}); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("late report: %v", err)
	}
	if err := e.svc.CompleteChatAttempt(ctx, step, "r1", domain.ChatFence); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("late completion: %v", err)
	}
	if err := e.svc.FailChatAttempt(ctx, step, "r1", domain.ChatFence, ChatFailure{Code: ChatFailureTimeout}); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("late failure: %v", err)
	}
	if c := e.turn(t, turn.ID); c.State != domain.ChatCancelled || len(e.answers(task.ID)) != 0 {
		t.Fatalf("turn %+v, answers %+v", c, e.answers(task.ID))
	}
	// A reconnecting runner that still runs it is told to stop it.
	if err := e.svc.ReconcileRunner(ctx, "r1", []AttemptReport{{StepID: step, Fence: domain.ChatFence, Running: true}}); err != nil {
		t.Fatal(err)
	}
	if cmds := e.disp.take(); !slices.Contains(cmds, "cancel r1 "+step+"/1 "+CancelReasonStale) {
		t.Fatalf("reconcile commands %v", cmds)
	}
}

// KIN-419 AC: the cap's time and token failures FAIL the turn with why; a turn past its cap FAILS and its CLI stops.
func TestChatTurnFailsAtItsCap(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	_, turn := e.askChat(t, "Why?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	step := domain.ChatStepPrefix + turn.ID
	if err := e.svc.FailChatAttempt(ctx, step, "r1", domain.ChatFence, ChatFailure{Code: ChatFailureBudget, Reason: "over"}); err != nil {
		t.Fatal(err)
	}
	if c := e.turn(t, turn.ID); c.State != domain.ChatFailed || !strings.Contains(c.Reason, "200000 tokens") {
		t.Fatalf("budget: %+v", c)
	}
	if a := e.audit.last(KindTaskChatFailed); a.Details["turn"] != turn.ID {
		t.Fatalf("audit %+v", a)
	}

	_, second := e.askChat(t, "And now?")
	e.schedule(t)
	e.disp.take()
	e.clock.Add(5*time.Minute + domain.ChatAnswerGrace)
	e.schedule(t)
	c := e.turn(t, second.ID)
	if c.State != domain.ChatFailed || !strings.Contains(c.Reason, "no answer within 5m0s") {
		t.Fatalf("overdue: %+v", c)
	}
	if cmds := e.disp.take(); !slices.Contains(cmds, "cancel r1 "+domain.ChatStepPrefix+second.ID+"/1 cancelled") {
		t.Fatalf("commands %v", cmds)
	}
}

// KIN-419 must-have (d): the runner and CLI holding the session of the task's latest attempt are preferred and the
// session is resumed there; a session of another task is never passed.
func TestChatResumesOnlyTheTasksOwnSession(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	e.router.set(func(r *fakeRouter) { r.chains["implementer"] = []domain.AgentChoice{{Agent: "claude"}} })
	e.pool.set("p1", chatRunner("r1"))
	worked := e.task(t, onlyStep())
	if _, err := e.svc.StartExecution(ctx, worked.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	ex, err := e.repo.LatestExecution(ctx, worked.ID)
	if err != nil || ex.Steps[0].RunnerID != "r1" {
		t.Fatalf("execution %+v %v", ex, err)
	}
	st := ex.Steps[0]
	if err := e.svc.StartStep(ctx, st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAgentReport(ctx, st.ID, "r1", st.Fence, domain.AgentReport{Session: "sess-worked"}); err != nil {
		t.Fatal(err)
	}
	e.disp.takeAssigned()
	// r0 sorts first, but r1 holds the session.
	e.pool.set("p1", chatRunner("r0"), chatRunner("r1"))
	other, err := e.svc.AskTaskChat(ctx, chatMember, e.task(t, onlyStep()).ID, "Unrelated?", "")
	if err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if _, err := e.svc.AskTaskChat(ctx, chatMember, worked.ID, "Why?", ""); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	as := e.chatAssigned()
	if len(as) != 2 {
		t.Fatalf("assigned %+v", as)
	}
	for _, a := range as {
		switch a.TaskID {
		case worked.ID:
			if a.Resume != "sess-worked" || !strings.Contains(a.Prompt, "continue the session") {
				t.Fatalf("own session: %+v", a)
			}
			if c := e.turn(t, strings.TrimPrefix(a.StepID, domain.ChatStepPrefix)); c.RunnerID != "r1" {
				t.Fatalf("not on the session's runner: %+v", c)
			}
		case other.Message.TaskID:
			if a.Resume != "" {
				t.Fatalf("another task's session passed: %+v", a)
			}
		}
	}
}

// KIN-419 AC: the context package has the plan, the step results, the PR, the log and the notes; nothing secret
// reaches the prompt — every untrusted text goes through the attempt log's redaction.
func TestChatPromptIsRedacted(t *testing.T) {
	t.Parallel()
	const secret = "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	e := newChatEnv()
	ctx := t.Context()
	notes := &memNotes{}
	e.svc.AgentNotes = notes
	e.router.set(func(r *fakeRouter) { r.chains["implementer"] = []domain.AgentChoice{{Agent: "claude"}} })
	e.pool.set("p1", chatRunner("r1"))
	task := e.task(t, onlyStep())
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	ex, _ := e.repo.LatestExecution(ctx, task.ID)
	st := ex.Steps[0]
	e.svc.Log = outputLog{out: map[string]string{st.ID: "running tests\nGITHUB_TOKEN=" + secret + "\nall green\n"}}
	if err := e.svc.StartStep(ctx, st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAgentReport(ctx, st.ID, "r1", st.Fence, domain.AgentReport{
		Result: "Done; used token " + secret + " to fetch"}); err != nil {
		t.Fatal(err)
	}
	_ = notes.CreateAgentNote(ctx, domain.AgentNote{ID: "n1", TaskID: task.ID, Text: "the key is " + secret})
	e.pool.set("p1", chatRunner("r9")) // no session runner: a fresh session
	e.disp.takeAssigned()
	if _, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Is "+secret+" still valid?", ""); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	as := e.chatAssigned()
	if len(as) != 1 {
		t.Fatalf("assigned %+v", as)
	}
	p := as[0].Prompt
	if strings.Contains(p, secret) {
		t.Fatalf("the secret reached the prompt:\n%s", p)
	}
	for _, want := range []string{"running tests", "all green", "Done; used token", "the key is", "Is ", `"only"`} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}
