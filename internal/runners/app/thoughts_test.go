package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func liveThoughts(now *time.Time, holder string) (*LiveThoughts, *int) {
	checks := 0
	return &LiveThoughts{TTL: time.Hour, Now: func() time.Time { return *now },
		Check: func(_ context.Context, runnerID, _ string, _ int64) error {
			checks++
			if runnerID != holder {
				return errors.New("stale")
			}
			return nil
		}}, &checks
}

func TestThoughtsWindowIsBoundedAndReadFromAPosition(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l, checks := liveThoughts(&now, "r1")
	add := func(text string) {
		t.Helper()
		if err := l.Add(t.Context(), "r1", protocol.Thinking{Step: "s", Fence: 1, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := l.View("s", 1, 0); ok {
		t.Fatal("a window before any message")
	}
	add("")
	if v, ok := l.View("s", 1, 0); !ok || v.Any || v.Active {
		t.Fatalf("announced only: %+v %v", v, ok)
	}
	add("\n\nFirst \x1b[31mthought\n")
	v, _ := l.View("s", 1, 0)
	if v.Text != "First [31mthought\n" || !v.Any || !v.Active {
		t.Fatalf("view %+v", v)
	}
	if again, _ := l.View("s", 1, v.Next); again.Text != "" || again.From != v.Next {
		t.Fatalf("nothing new: %+v", again)
	}
	for range 2000 {
		add(strings.Repeat("мысль ", 20) + "\n")
	}
	if *checks != 1 {
		t.Fatalf("%d checks of the attempt within one keepalive", *checks)
	}
	late, _ := l.View("s", 1, v.Next)
	if len(late.Text) > MaxThoughtWindow || late.From <= v.Next || late.From+int64(len(late.Text)) != late.Next || !utf8.ValidString(late.Text) {
		t.Fatalf("window: %d bytes from %d to %d", len(late.Text), late.From, late.Next)
	}
	if old, _ := l.View("s", 1, late.Next+50); old.From != late.From { // a position of before a restart
		t.Fatalf("from %d", old.From)
	}
	now = now.Add(time.Minute)
	if v, _ := l.View("s", 1, 0); v.Active {
		t.Fatal("still thinking after a quiet minute")
	}
}

func TestThoughtsBelongToTheRunnerThatHoldsTheAttempt(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l, _ := liveThoughts(&now, "r1")
	m := protocol.Thinking{Step: "s", Fence: 1, Text: "token=ghp_" + strings.Repeat("a1B", 12) + "\n"}
	if err := l.Add(t.Context(), "r2", m); !errors.Is(err, ErrNotTheAttempt) {
		t.Fatalf("another runner: %v", err)
	}
	if err := l.Add(t.Context(), "r1", m); err != nil {
		t.Fatal(err)
	}
	if v, _ := l.View("s", 1, 0); strings.Contains(v.Text, "ghp_") || v.Text == "" {
		t.Fatalf("not masked: %q", v.Text)
	}
	if err := l.Add(t.Context(), "r2", m); !errors.Is(err, ErrNotTheAttempt) {
		t.Fatalf("another runner later: %v", err)
	}
	l.End("r2", "s", 1)
	if _, ok := l.View("s", 1, 0); !ok {
		t.Fatal("another runner ended the attempt")
	}
	l.End("r1", "s", 1)
	if _, ok := l.View("s", 1, 0); ok {
		t.Fatal("kept after the end")
	}
}

// An attempt taken away from its runner (cancelled, its lease lost): the next check of its thinking deletes what there is.
func TestThoughtsOfAnAttemptTakenAwayAreDeleted(t *testing.T) {
	t.Parallel()
	now, stale := time.Unix(1000, 0), false
	l := &LiveThoughts{TTL: time.Hour, Now: func() time.Time { return now }, Check: func(context.Context, string, string, int64) error {
		if stale {
			return errors.New("stale")
		}
		return nil
	}}
	m := protocol.Thinking{Step: "s", Fence: 1, Text: "x"}
	if err := l.Add(t.Context(), "r1", m); err != nil {
		t.Fatal(err)
	}
	now, stale = now.Add(protocol.ThinkingKeepaliveSeconds*time.Second), true
	if err := l.Add(t.Context(), "r1", m); !errors.Is(err, ErrNotTheAttempt) {
		t.Fatal(err)
	}
	if _, ok := l.View("s", 1, 0); ok {
		t.Fatal("still there")
	}
}

func TestThoughtsOfASilentRunnerAreDeleted(t *testing.T) {
	t.Parallel()
	l := &LiveThoughts{TTL: 20 * time.Millisecond, Check: func(context.Context, string, string, int64) error { return nil }}
	if err := l.Add(t.Context(), "r1", protocol.Thinking{Step: "s", Fence: 1, Text: "x"}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, ok := l.View("s", 1, 0); !ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the window outlived its time")
		}
	}
}

func TestThoughtsWindowsAreBounded(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l, _ := liveThoughts(&now, "r1")
	for i := range int64(MaxThoughtWindows + 5) {
		now = now.Add(time.Second)
		if err := l.Add(t.Context(), "r1", protocol.Thinking{Step: "s", Fence: i + 1, Hidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	if len(l.windows) != MaxThoughtWindows {
		t.Fatalf("%d windows", len(l.windows))
	}
	if _, ok := l.View("s", 1, 0); ok {
		t.Fatal("the oldest window is still there")
	}
}

// KIN-371: an older runner's output still holds the CLI's thinking: it is cut out before it is stored, and from what was
// stored before when it is read.
func TestThinkingInAnOlderRunnersOutputIsNotStored(t *testing.T) {
	t.Parallel()
	const mark = "MARK-0b6d"
	data := `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"` + mark + `"}]}}` + "\n" +
		`{"type":"item.completed","item":{"type":"reasoning","text":"` + mark + `"}}` + "\n" +
		"kept thinking\n" +
		`the end of ` + mark + `","signature":"c2ln"}]},"session_id":"s"}` + "\n" + // cut by the chunk before
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"` + mark // cut by the chunk's end
	body, _ := json.Marshal(protocol.Output{Stream: "stdout", Data: data})
	var o protocol.Output
	if err := json.Unmarshal(redactBody(protocol.EventOutput, body), &o); err != nil || o.Data != "kept thinking\n" {
		t.Fatalf("stored %q %v", o.Data, err)
	}
}

// The attempt ends (its page finds it over, or another session reports it) while a message of it is being checked.
func TestThoughtsOfAnAttemptThatEndsMeanwhileAreNotKept(t *testing.T) {
	t.Parallel()
	l := &LiveThoughts{}
	l.Check = func(context.Context, string, string, int64) error { l.Forget("s", 1); return nil }
	if err := l.Add(t.Context(), "r1", protocol.Thinking{Step: "s", Fence: 1, Text: "x"}); !errors.Is(err, ErrNotTheAttempt) {
		t.Fatalf("added: %v", err)
	}
	if _, ok := l.View("s", 1, 0); ok {
		t.Fatal("a window for an attempt that ended")
	}
}

// KIN-420: a chat turn's answer is held beside its thinking: masked again, without control characters, bounded, read
// from a position; a runner that does not hold the turn's fence gets nothing shown and its window goes; the turn's end
// drops it.
func TestAnswerWindowIsMaskedBoundedAndFenced(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l, _ := liveThoughts(&now, "r1")
	add := func(runner string, m protocol.Thinking) error {
		m.Step, m.Fence = "chat-1", 2
		return l.Add(t.Context(), runner, m)
	}
	if _, ok := l.Answer("chat-1", 2, 0); ok {
		t.Fatal("an answer before any message")
	}
	if err := add("r1", protocol.Thinking{Text: "hmm\n", Answer: "\n\nThe \x1b[1mplan\x1b[0m: token=ghp_" + strings.Repeat("a1B", 12) + "\n"}); err != nil {
		t.Fatal(err)
	}
	a, ok := l.Answer("chat-1", 2, 0)
	if !ok || strings.Contains(a.Text, "a1Ba1B") || strings.Contains(a.Text, "\x1b") || !strings.HasPrefix(a.Text, "The [1mplan") ||
		a.From != 0 || a.Next != int64(len(a.Text)) {
		t.Fatalf("answer %+v", a)
	}
	if th, _ := l.View("chat-1", 2, 0); th.Text != "hmm\n" {
		t.Fatalf("the thinking is apart: %+v", th)
	}
	if again, _ := l.Answer("chat-1", 2, a.Next); again.Text != "" || again.From != a.Next {
		t.Fatalf("nothing new: %+v", again)
	}
	for range 2000 {
		if err := add("r1", protocol.Thinking{Answer: strings.Repeat("ответ ", 20) + "\n"}); err != nil {
			t.Fatal(err)
		}
	}
	late, _ := l.Answer("chat-1", 2, a.Next)
	if len(late.Text) > MaxAnswerWindow || late.From <= a.Next || late.From+int64(len(late.Text)) != late.Next || !utf8.ValidString(late.Text) {
		t.Fatalf("window: %d bytes from %d to %d", len(late.Text), late.From, late.Next)
	}
	if err := add("r2", protocol.Thinking{Answer: "stale\n"}); !errors.Is(err, ErrNotTheAttempt) {
		t.Fatalf("a runner without the fence: %v", err)
	}
	if v, ok := l.Answer("chat-1", 2, 0); ok && strings.Contains(v.Text, "stale") {
		t.Fatalf("a stale runner's answer is shown: %+v", v)
	}
	if err := add("r1", protocol.Thinking{Answer: "x\n"}); err != nil {
		t.Fatal(err)
	}
	l.End("r1", "chat-1", 2)
	if _, ok := l.Answer("chat-1", 2, 0); ok {
		t.Fatal("the answer outlived the turn")
	}
}
