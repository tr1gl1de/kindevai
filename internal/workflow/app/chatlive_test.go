package app

import (
	"errors"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// liveChat is the runners context's in-memory windows of one turn: what its runner streamed so far.
type liveChat struct {
	mu        sync.Mutex
	step      string
	fence     int64
	thinking  *AttemptThinking
	answer    *ChatAnswerText
	asked     []int64 // the positions asked for
	forgotten int
}

func (l *liveChat) Thinking(step string, fence, after int64) (AttemptThinking, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if step != l.step || fence != l.fence || l.thinking == nil {
		return AttemptThinking{}, false
	}
	l.asked = append(l.asked, after)
	return *l.thinking, true
}

func (l *liveChat) Answer(step string, fence, after int64) (ChatAnswerText, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if step != l.step || fence != l.fence || l.answer == nil {
		return ChatAnswerText{}, false
	}
	l.asked = append(l.asked, after)
	return *l.answer, true
}

func (l *liveChat) Forget(string, int64) { l.mu.Lock(); l.forgotten++; l.mu.Unlock() }

// KIN-420 AC: while a turn runs, anyone who may read the task sees its answer as it is written and its thinking apart
// (in memory only); a stranger sees nothing; once the turn ends no live text is shown and the stored answer stands.
func TestTaskChatLiveStreamsTheAnswerWhileTheTurnRuns(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ctx := t.Context()
	task, turn := e.askChat(t, "Why the new table?")

	got, err := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0)
	if err != nil || got.Answer.State != ThinkingOff || got.Thinking.State != ThinkingOff || got.Turn.ID != turn.ID {
		t.Fatalf("switched off: %+v %v", got, err)
	}
	live := &liveChat{}
	e.svc.Thinking, e.svc.Answers = live, live
	if got, err := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0); err != nil ||
		got.Answer.State != ThinkingWaiting || got.Turn.State != domain.ChatQueued {
		t.Fatalf("queued: %+v %v", got, err)
	}

	e.pool.set("p1", chatRunner("r1"))
	e.schedule(t)
	c := e.turn(t, turn.ID)
	if got, _ := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0); got.Answer.State != ThinkingNone {
		t.Fatalf("a runner that sends nothing: %+v", got)
	}
	live.mu.Lock()
	live.step, live.fence = c.StepID(), c.Fence
	live.answer = &ChatAnswerText{Text: "The table <b>keeps</b>", From: 3, Next: 25}
	live.thinking = &AttemptThinking{State: ThinkingText, Text: "hm", Next: 2, Active: true}
	live.mu.Unlock()
	guest := auth.Principal{UserID: "guest"} // sees the project's tasks, may not ask
	got, err = e.svc.TaskChatLive(ctx, guest, task.ID, turn.ID, 3, 1)
	if err != nil || got.Answer != (ChatLiveAnswer{State: ThinkingText, Text: "The table <b>keeps</b>", From: 3, Next: 25}) ||
		got.Thinking.Text != "hm" || !got.Thinking.Active || got.Turn.State != domain.ChatRunning {
		t.Fatalf("running: %+v %v", got, err)
	}
	live.mu.Lock()
	if len(live.asked) != 2 || live.asked[0] != 3 || live.asked[1] != 1 {
		t.Fatalf("positions asked %v", live.asked)
	}
	live.answer = &ChatAnswerText{Next: 0}
	live.mu.Unlock()
	if got, _ := e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0); got.Answer.State != ThinkingWaiting {
		t.Fatalf("nothing written yet: %+v", got)
	}

	for _, who := range []auth.Principal{{UserID: "zoe"}, {UserID: "nobody"}} {
		if _, err := e.svc.TaskChatLive(ctx, who, task.ID, turn.ID, 0, 0); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: %v", who.UserID, err)
		}
	}
	other, _ := e.askChat(t, "Another task")
	if _, err := e.svc.TaskChatLive(ctx, chatMember, other.ID, turn.ID, 0, 0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a turn of another task: %v", err)
	}

	if err := e.svc.CompleteChatAttempt(ctx, c.StepID(), "r1", c.Fence, domain.AgentReport{Result: "The table keeps history."}); err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.TaskChatLive(ctx, chatMember, task.ID, turn.ID, 0, 0)
	if err != nil || got.Answer.State != ThinkingEnded || got.Answer.Text != "" || got.Thinking.State != ThinkingEnded ||
		got.Turn.State != domain.ChatAnswered {
		t.Fatalf("answered: %+v %v", got, err)
	}
	if live.forgotten != 0 {
		t.Fatal("reading an ended turn forgot live windows (the turn's end event and the TTL do)")
	}
	if as := e.answers(task.ID); len(as) != 1 || as[0].Text != "The table keeps history." {
		t.Fatalf("stored answers %+v", as)
	}
}
