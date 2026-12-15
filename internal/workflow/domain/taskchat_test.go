package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var chatAt = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

// KIN-417 AC: a question is trimmed, not empty, within the chat's length; any task state takes one.
func TestNewChatQuestion(t *testing.T) {
	t.Parallel()
	lim := DefaultDiscussionLimits()
	for _, s := range []TaskState{TaskCreated, TaskReady, TaskRunning, TaskBlocked, TaskCompleted, TaskFailed, TaskCancelled} {
		m, err := NewChatQuestion("m1", Task{ID: "t1", State: s}, "u1", "  Why this table?  ", "key-0001", lim, chatAt)
		if err != nil || m.Text != "Why this table?" || m.Role != RoleUser || m.Author != "u1" || m.TaskID != "t1" ||
			m.RequestKey != "key-0001" || !m.CreatedAt.Equal(chatAt) {
			t.Fatalf("%s: %+v %v", s, m, err)
		}
	}
	if _, err := NewChatQuestion("m2", Task{ID: "t1"}, "u1", " \n ", "", lim, chatAt); err == nil {
		t.Fatal("an empty question is refused")
	}
	if _, err := NewChatQuestion("m3", Task{ID: "t1"}, "u1", "a\x00b", "", lim, chatAt); err == nil {
		t.Fatal("a NUL byte is refused")
	}
	var le *LimitError
	long := strings.Repeat("я", lim.MaxMessageChars+1)
	if _, err := NewChatQuestion("m4", Task{ID: "t1"}, "u1", long, "", lim, chatAt); !errors.As(err, &le) ||
		le.Code != LimitMessageTooLong || le.Limit != lim.MaxMessageChars {
		t.Fatalf("too long: %v", err)
	}
}

// KIN-417 AC: turn states QUEUED → RUNNING → ANSWERED | FAILED | CANCELLED; only a FAILED turn is sent again, as the
// question's next turn.
func TestChatTurnLifecycle(t *testing.T) {
	t.Parallel()
	q := ChatMessage{ID: "m1", TaskID: "t1", Role: RoleUser, Author: "u1"}
	turn := NewChatTurn("c1", q, "u1", 1, chatAt)
	if turn.State != ChatQueued || turn.MessageID != "m1" || turn.TaskID != "t1" || turn.Number != 1 || !turn.State.Active() {
		t.Fatalf("new turn %+v", turn)
	}
	if err := turn.Answer(chatAt); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a queued turn has no answer yet: %v", err)
	}
	if _, err := turn.Retry("c2", "u1", chatAt); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a queued turn is not sent again: %v", err)
	}
	if err := turn.Start("r1", "claude", 7, chatAt.Add(time.Second)); err != nil || turn.State != ChatRunning ||
		turn.RunnerID != "r1" || turn.Agent != "claude" || turn.Fence != 7 || turn.StartedAt == nil {
		t.Fatalf("start: %+v %v", turn, err)
	}
	if err := turn.Start("r2", "codex", 8, chatAt); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a running turn does not start again: %v", err)
	}
	if err := turn.Fail("  the answer took longer than 5m  ", chatAt.Add(time.Minute)); err != nil || turn.State != ChatFailed ||
		turn.Reason != "the answer took longer than 5m" || turn.EndedAt == nil || turn.State.Active() {
		t.Fatalf("fail: %+v %v", turn, err)
	}
	if err := turn.Cancel(chatAt); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a failed turn is not cancelled: %v", err)
	}
	next, err := turn.Retry("c2", "u2", chatAt.Add(2*time.Minute))
	if err != nil || next.ID != "c2" || next.MessageID != "m1" || next.Number != 2 || next.State != ChatQueued || next.CreatedBy != "u2" {
		t.Fatalf("retry: %+v %v", next, err)
	}
	if err := next.Start("r1", "claude", 9, chatAt); err != nil {
		t.Fatal(err)
	}
	if err := next.Answer(chatAt.Add(3 * time.Minute)); err != nil || next.State != ChatAnswered || next.EndedAt == nil {
		t.Fatalf("answer: %+v %v", next, err)
	}
	if _, err := next.Retry("c3", "u1", chatAt); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("an answered turn is not sent again: %v", err)
	}

	queued := NewChatTurn("c4", q, "u1", 1, chatAt)
	if err := queued.Cancel(chatAt.Add(time.Second)); err != nil || queued.State != ChatCancelled || queued.EndedAt == nil {
		t.Fatalf("cancel a queued turn: %+v %v", queued, err)
	}
	running := NewChatTurn("c5", q, "u1", 1, chatAt)
	_ = running.Start("r1", "claude", 1, chatAt)
	if err := running.Cancel(chatAt); err != nil || running.State != ChatCancelled {
		t.Fatalf("cancel a running turn: %+v %v", running, err)
	}
	for _, s := range []ChatTurnState{ChatQueued, ChatRunning, ChatAnswered, ChatFailed, ChatCancelled} {
		if !s.Valid() {
			t.Errorf("%s is a turn state", s)
		}
	}
	if ChatTurnState("PENDING").Valid() {
		t.Error("PENDING is no turn state")
	}
}

// KIN-417: an answer is the assistant's message of its turn, its text bounded.
func TestNewChatAnswer(t *testing.T) {
	t.Parallel()
	q := ChatMessage{ID: "m1", TaskID: "t1", Role: RoleUser, Author: "u1"}
	turn := NewChatTurn("c1", q, "u1", 1, chatAt)
	a := NewChatAnswer("a1", turn, "claude", "opus", strings.Repeat("x", MaxAnswerBytes+10), AgentUsage{InputTokens: 5}, -time.Second, chatAt)
	if a.Role != RoleAssistant || a.ReplyTo != "m1" || a.TurnID != "c1" || a.Author != "agent/claude" || len(a.Text) != MaxAnswerBytes ||
		a.Work != 0 || a.Usage.InputTokens != 5 || a.Model != "opus" {
		t.Fatalf("answer %+v", a)
	}
}

// KIN-417 AC: a queued turn says why it waits: no runner of the project online, every CLI at its usage limit, every
// runner busy, or no AI CLI enabled.
func TestChatWaitReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		cands int
		chain bool
		why   Reason
		want  ChatWait
	}{
		{"no runner online", 0, true, Reason{}, ChatWaitNoRunner},
		{"no CLI enabled", 2, false, Reason{}, ChatWaitNoAgent},
		{"usage limit", 1, true, Reason{Code: WaitCLILimit, Detail: "until 12:00"}, ChatWaitCLILimit},
		{"busy", 1, true, Reason{Code: WaitRunner, Detail: DetailRunnersAtLimit}, ChatWaitBusy},
		{"no runner with the CLI", 1, true, Reason{Code: WaitRunner, Detail: "no runner has claude"}, ChatWaitNoRunner},
		{"agent blocked", 1, true, Reason{Code: WaitAgent, Detail: "off"}, ChatWaitNoAgent},
	}
	for _, c := range cases {
		if got := ChatWaitFor(c.cands, c.chain, c.why); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// KIN-417 owner default: the per-answer cap is 5 minutes and 200k tokens, set with the discussion limits.
func TestChatAnswerCapLimits(t *testing.T) {
	t.Parallel()
	d := DefaultDiscussionLimits()
	if d.ChatAnswerTimeout != 5*time.Minute || d.ChatAnswerTokens != 200_000 || d.MaxMessagesPerHour != 30 {
		t.Fatalf("defaults %+v", d)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*DiscussionLimits){
		func(l *DiscussionLimits) { l.ChatAnswerTimeout = 30 * time.Second },
		func(l *DiscussionLimits) { l.ChatAnswerTimeout = 2 * time.Hour },
		func(l *DiscussionLimits) { l.ChatAnswerTokens = 999 },
		func(l *DiscussionLimits) { l.ChatAnswerTokens = MaxChatAnswerTokens + 1 },
	} {
		l := d
		bad(&l)
		var ve *ValidationError
		if err := l.Validate(); !errors.As(err, &ve) {
			t.Errorf("%+v accepted", l)
		}
	}
}
