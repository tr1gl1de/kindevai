package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// toolLog is the runners context's record of attempts' tool events, by step and fence.
type toolLog struct {
	mu    sync.Mutex
	evs   map[string][]domain.ToolEvent // step/fence → events
	asked []int
}

func fakeToolKey(step string, fence int64) string { return step + "/" + string(rune('0'+fence)) }

func (l *toolLog) set(step string, fence int64, evs ...domain.ToolEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.evs == nil {
		l.evs = map[string][]domain.ToolEvent{}
	}
	l.evs[fakeToolKey(step, fence)] = evs
}

func (l *toolLog) AttemptTools(_ context.Context, step string, fence int64, limit int) ([]domain.ToolEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, limit)
	evs := l.evs[fakeToolKey(step, fence)]
	return evs[max(0, len(evs)-limit):], nil // the newest limit, as the log reads them
}

func toolUse(id, tool, input string, at time.Time) domain.ToolEvent {
	return domain.ToolEvent{ID: id, Tool: tool, Input: input, At: at}
}

func toolResult(id, out string, at time.Time) domain.ToolEvent {
	return domain.ToolEvent{Result: true, ID: id, Output: out, At: at}
}

// KIN-497 AC: while a turn runs its tool calls show live (a call without a result is running); once answered, the
// stored answer carries the calls of the turn that wrote it, read from the attempt's durable events in bounds.
func TestTaskChatShowsTheTurnsToolCalls(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	log := &toolLog{}
	e.svc.Tools = log
	task, turn := e.askChat(t, "Why the new table?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	c := e.turn(t, turn.ID)
	log.set(c.StepID(), c.Fence, toolUse("a", "Read", `{"file_path":"db.sql"}`, t0), toolResult("a", "CREATE TABLE", t0.Add(2*time.Second)),
		toolUse("b", "Bash", `{"command":"git log"}`, t0.Add(3*time.Second)))

	live, err := e.svc.TaskChatLive(ctx, auth.Principal{UserID: "guest"}, task.ID, turn.ID, 0, 0)
	if err != nil || live.Tools == nil || len(live.Tools.Calls) != 2 {
		t.Fatalf("live tools %+v %v", live.Tools, err)
	}
	if a, b := live.Tools.Calls[0], live.Tools.Calls[1]; a.Status != domain.ToolDone || a.Duration != 2*time.Second ||
		a.Output != "CREATE TABLE" || b.Status != domain.ToolRunning || b.Summary != "git log" {
		t.Fatalf("live calls %+v", live.Tools.Calls)
	}
	if len(log.asked) != 1 || log.asked[0] != domain.MaxToolEventsRead+1 {
		t.Fatalf("read limits %v", log.asked)
	}

	if err := e.svc.CompleteChatAttempt(ctx, c.StepID(), "r1", c.Fence, domain.AgentReport{Result: "Because of history."}); err != nil {
		t.Fatal(err)
	}
	th, err := e.svc.TaskChat(ctx, chatMember, task.ID)
	if err != nil || len(th.Messages) != 2 {
		t.Fatalf("thread %+v %v", th, err)
	}
	q, a := th.Messages[0], th.Messages[1]
	if q.Tools != nil || a.Tools == nil || len(a.Tools.Calls) != 2 || a.Tools.Calls[1].Status != domain.ToolUnknown {
		t.Fatalf("answer tools %+v, question tools %+v", a.Tools, q.Tools)
	}
	if live, _ := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0); live.Tools != nil {
		t.Fatalf("an ended turn shows no live tools: %+v", live.Tools)
	}

	// Switched off (no log): no tools anywhere, the chat works as before.
	e.svc.Tools = nil
	if th, err := e.svc.TaskChat(ctx, chatMember, task.ID); err != nil || th.Messages[1].Tools != nil {
		t.Fatalf("without a log: %+v %v", th.Messages, err)
	}
}

// KIN-497: only the newest MaxToolTurns answers of a thread carry their calls (the payload stays bounded).
func TestTaskChatToolCallsOfTheNewestAnswersOnly(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	log := &toolLog{}
	e.svc.Tools = log
	e.svc.Discussion = chatTurns{limitsOnly: limitsOnly{lim: domain.DiscussionLimits{MaxMessageChars: 100, MaxMessagesPerPlan: 50,
		MaxMessagesPerHour: 50, AnswerTimeout: time.Minute, ChatAnswerTimeout: 5 * time.Minute, ChatAnswerTokens: 200_000,
		ChatQueueTimeout: time.Hour}}}
	task := e.task(t, onlyStep())
	e.pool.set("p1", chatRunner("r1"))
	for i := range MaxToolTurns + 2 {
		got, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, "q"+string(rune('a'+i)), "")
		if err != nil {
			t.Fatal(err)
		}
		e.schedule(t)
		c := e.turn(t, got.Turn.ID)
		log.set(c.StepID(), c.Fence, toolUse("x", "Read", "{}", t0))
		if err := e.svc.CompleteChatAttempt(ctx, c.StepID(), "r1", c.Fence, domain.AgentReport{Result: "a"}); err != nil {
			t.Fatal(err)
		}
	}
	th, err := e.svc.TaskChat(ctx, chatOwner, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	with, answers := 0, 0
	for i, m := range th.Messages {
		if m.Message.Role != domain.RoleAssistant {
			continue
		}
		answers++
		if m.Tools != nil {
			with++
		} else if with > 0 {
			t.Fatalf("an older answer (%d) has tools after a newer one had none", i)
		}
	}
	if answers < MaxToolTurns+1 || with != MaxToolTurns {
		t.Fatalf("%d of %d answers carry tools", with, answers)
	}
}

// KIN-497 AC (task talk): the tool calls of a task's step attempt, for anyone who may see its log (running while the
// attempt runs); an outsider, another task's attempt or an unknown fence is not found; without a log there are none.
func TestAttemptToolsAreScopedToTheTask(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	task, step, fence := mockRunning(t, e, "success")
	if err := e.svc.StartStepAt(ctx, step, "r1", fence, t0, "mock"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.AttemptTools(ctx, member, task.ID, step, fence); err != nil || len(got.Calls) != 0 {
		t.Fatalf("without a log: %+v %v", got, err)
	}
	log := &toolLog{}
	log.set(step, fence, toolUse("a", "Edit", `{"file_path":"a.go"}`, t0))
	e.svc.Tools = log
	got, err := e.svc.AttemptTools(ctx, member, task.ID, step, fence)
	if err != nil || len(got.Calls) != 1 || got.Calls[0].Status != domain.ToolRunning || got.Calls[0].Summary != "a.go" {
		t.Fatalf("tools %+v %v", got, err)
	}
	otherTask, _ := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Other"})
	for name, call := range map[string]func() error{
		"outsider":      func() error { _, err := e.svc.AttemptTools(ctx, other, task.ID, step, fence); return err },
		"another task":  func() error { _, err := e.svc.AttemptTools(ctx, member, otherTask.ID, step, fence); return err },
		"unknown fence": func() error { _, err := e.svc.AttemptTools(ctx, member, task.ID, step, fence+1); return err },
	} {
		if err := call(); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v, want not found", name, err)
		}
	}
}

// KIN-497 review: a finished attempt's calls never change, so a thread polled again reads them from the cache, not from
// the attempt log; a running turn is read anew every time.
func TestFinishedTurnsToolCallsAreReadOnce(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	log := &toolLog{}
	e.svc.Tools, e.svc.ToolCache = log, &ToolCache{}
	task, turn := e.askChat(t, "Why?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	c := e.turn(t, turn.ID)
	log.set(c.StepID(), c.Fence, toolUse("a", "Read", "{}", t0))
	for range 2 {
		if _, err := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	if len(log.asked) != 2 {
		t.Fatalf("a running turn is read every time: %d reads", len(log.asked))
	}
	if err := e.svc.CompleteChatAttempt(ctx, c.StepID(), "r1", c.Fence, domain.AgentReport{Result: "a"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		th, err := e.svc.TaskChat(ctx, chatMember, task.ID)
		if err != nil || th.Messages[1].Tools == nil || len(th.Messages[1].Tools.Calls) != 1 {
			t.Fatalf("thread %+v %v", th.Messages, err)
		}
	}
	if len(log.asked) != 3 {
		t.Fatalf("the finished turn was read %d times, want once", len(log.asked)-2)
	}
}

// KIN-497 review: older calls are said to be left out only when more events exist than were shown.
func TestToolCallsEarlierOnlyWhenMoreEventsExist(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	log := &toolLog{}
	e.svc.Tools = log
	for _, n := range []int{domain.MaxToolEventsRead, domain.MaxToolEventsRead + 1} {
		var evs []domain.ToolEvent // n events: MaxTurnToolCalls calls with their results, and one older event for n+1
		for i := range domain.MaxTurnToolCalls {
			id := string(rune('A' + i))
			at := t0.Add(time.Duration(i) * time.Second)
			evs = append(evs, toolUse(id, "Read", "{}", at), toolResult(id, "ok", at))
		}
		if n > len(evs) {
			evs = append([]domain.ToolEvent{toolUse("old", "Read", "{}", t0.Add(-time.Second))}, evs...)
		}
		log.set("s", 1, evs...)
		got, err := e.svc.toolCalls(ctx, "s", 1, false)
		if err != nil {
			t.Fatal(err)
		}
		if want := n > domain.MaxToolEventsRead; got.Earlier != want {
			t.Fatalf("%d events: earlier %v, want %v", n, got.Earlier, want)
		}
	}
}

// KIN-540 AC: a running turn's tool calls come within one poll of the relay's log, and a reader that reconnects with its
// cursor gets only what is new (a call still running comes again), never the whole turn.
func TestTaskChatLiveToolsAreIncremental(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	log := &toolLog{}
	e.svc.Tools = log
	task, turn := e.askChat(t, "Why?")
	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	c := e.turn(t, turn.ID)
	log.set(c.StepID(), c.Fence, toolUse("a", "Read", `{"file_path":"db.sql"}`, t0), toolResult("a", "ok", t0.Add(time.Second)),
		toolUse("b", "Bash", `{"command":"git log"}`, t0.Add(2*time.Second)))
	first, err := e.svc.TaskChatLiveFrom(ctx, chatMember, task.ID, turn.ID, LiveCursors{})
	if err != nil || first.Tools == nil || len(first.Tools.Calls) != 2 || first.ToolsNext != t0.Add(2*time.Second).UnixNano() {
		t.Fatalf("first read %+v %v", first, err)
	}
	log.set(c.StepID(), c.Fence, toolUse("a", "Read", `{"file_path":"db.sql"}`, t0), toolResult("a", "ok", t0.Add(time.Second)),
		toolUse("b", "Bash", `{"command":"git log"}`, t0.Add(2*time.Second)), toolResult("b", "log", t0.Add(3*time.Second)),
		toolUse("c", "Edit", `{"file_path":"x"}`, t0.Add(4*time.Second)))
	next, err := e.svc.TaskChatLiveFrom(ctx, chatMember, task.ID, turn.ID, LiveCursors{Tools: first.ToolsNext})
	if err != nil || next.Tools == nil || len(next.Tools.Calls) != 2 || next.Tools.Calls[0].ID != "b" || next.Tools.Calls[0].Status != domain.ToolDone ||
		next.Tools.Calls[1].ID != "c" || next.ToolsNext != t0.Add(4*time.Second).UnixNano() {
		t.Fatalf("incremental read %+v %v", next, err)
	}
	quiet, err := e.svc.TaskChatLiveFrom(ctx, chatMember, task.ID, turn.ID, LiveCursors{Tools: t0.Add(5 * time.Second).UnixNano()})
	if err != nil || quiet.Tools != nil || quiet.ToolsNext != t0.Add(5*time.Second).UnixNano() {
		t.Fatalf("nothing new %+v %v", quiet, err)
	}
}
