package domain

import (
	"testing"
	"time"
)

// KIN-620: what a person types or pastes to an agent is cleaned where it enters.
func TestAPersonsMessagesAreCleaned(t *testing.T) {
	t.Parallel()
	const dirty, want = "  Fix\U000E0070\u3164 the login\u200b ", "Fix the login"
	lim, now := DiscussionLimits{MaxMessageChars: 100}, time.Now()
	m, err := NewUserMessage("m", "t", "u", 1, dirty, lim, now)
	if err != nil || m.Text != want {
		t.Errorf("plan chat %+q %v", m.Text, err)
	}
	q, err := NewChatQuestion("q", Task{ID: "t"}, "u", dirty, "", lim, now)
	if err != nil || q.Text != want {
		t.Errorf("task chat %+q %v", q.Text, err)
	}
	n, err := NewAgentNote("n", Task{ID: "t", State: TaskRunning}, "u", dirty, lim, now)
	if err != nil || n.Text != want {
		t.Errorf("note %+q %v", n.Text, err)
	}
	if _, err := NewUserMessageWithAttachments("m", "t", "u", 1, "\u200b\u3164", 0, lim, now); err == nil {
		t.Error("an empty message passes")
	}
	a, err := NewUserMessageWithAttachments("m", "t", "u", 1, "\u200b\u3164", 1, lim, now)
	if err != nil || a.Text != "" {
		t.Errorf("files only %+q %v", a.Text, err)
	}
}

func TestTitlesHoldNoLineSeparators(t *testing.T) {
	t.Parallel()
	task, err := NewTask("t", "p", "Fix\u2028the\u2029login", "", "u", time.Now())
	if err != nil || task.Title != "Fix the login" {
		t.Errorf("%+q %v", task.Title, err)
	}
	if _, err := task.Retitle("A\u2028B", time.Now()); err != nil || task.Title != "A B" {
		t.Errorf("%+q %v", task.Title, err)
	}
	p := Plan{Steps: []PlanStep{{Title: "A\u2028B"}}}.Cleaned()
	if p.Steps[0].Title != "A B" {
		t.Errorf("%+q", p.Steps[0].Title)
	}
}

func TestAgentTextOfTrackerOutcomesUsesTheOneSet(t *testing.T) {
	t.Parallel()
	if got := CleanAgentText("a\U000E0070\u3164\u2800b\n\u0007c"); got != "ab\nc" {
		t.Errorf("%+q", got)
	}
}
