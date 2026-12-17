package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// AC (KIN-498): a decision answerable in the chat asks to choose below; one that is not still says to open the task.
func TestADecisionMessageSaysWhereToAnswer(t *testing.T) {
	t.Parallel()
	opts := []domain.DecisionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}
	in := domain.TaskEvent{Kind: domain.TaskEventDecision, DecisionID: "d1", Options: opts, InChat: true, Question: "Which?"}
	if got := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{in}); !strings.Contains(got,
		"The agent asks for your decision: choose an option below or open the task.") {
		t.Fatalf("en = %q", got)
	}
	if got := domain.RenderTaskEvents(domain.LangRU, "Fix", "Shop", []domain.TaskEvent{in}); !strings.Contains(got,
		"Агент просит вашего решения: выберите вариант ниже или откройте задачу.") {
		t.Fatalf("ru = %q", got)
	}
	app := in
	app.InChat = false
	if got := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{app}); !strings.Contains(got,
		"open the task to answer") {
		t.Fatalf("in app = %q", got)
	}
}

// AC (KIN-498): an option's button label is the agent's label as one plain, short line.
func TestADecisionButtonIsOnePlainShortLine(t *testing.T) {
	t.Parallel()
	if got := domain.DecisionButtonLabel("Use\u202e SQLite\x00\nnow"); got != "Use SQLite now" {
		t.Fatalf("%q", got)
	}
	long := domain.DecisionButtonLabel(strings.Repeat("я", 200))
	if n := len([]rune(long)); n > 48 || !strings.HasSuffix(long, "…") {
		t.Fatalf("%d runes: %q", n, long)
	}
	if got := domain.DecisionButtonLabel(" \u200b "); got != "—" {
		t.Fatalf("empty label %q", got)
	}
}

// AC (KIN-498): when the request closes, its message says who answered what, through which channel and when — or
// that it expired or was cancelled — in the recipient's language, below the original text.
func TestAClosedDecisionIsShownBelowTheMessage(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 17, 10, 5, 0, 0, time.UTC)
	for _, c := range []struct {
		l    domain.Language
		s    domain.DecisionStatus
		want string
	}{
		{domain.LangEN, domain.DecisionStatus{State: "answered", Label: "Files", By: "maxim", Channel: "telegram", At: at},
			"Answered: «Files» — maxim, in Telegram, 2026-12-17 10:05 UTC."},
		{domain.LangRU, domain.DecisionStatus{State: "answered", Label: "Files", By: "maxim", Channel: "telegram", At: at},
			"Ответ: «Files» — maxim, в Telegram, 2026-12-17 10:05 UTC."},
		{domain.LangEN, domain.DecisionStatus{State: "answered", Label: "Files", By: "maxim", Channel: "web", At: at},
			"Answered: «Files» — maxim, in the app, 2026-12-17 10:05 UTC."},
		{domain.LangRU, domain.DecisionStatus{State: "answered", Label: "Files", By: "maxim", Channel: "web", At: at},
			"Ответ: «Files» — maxim, в приложении, 2026-12-17 10:05 UTC."},
		{domain.LangEN, domain.DecisionStatus{State: "expired", At: at},
			"The decision request expired at 2026-12-17 10:05 UTC: nobody answered in time."},
		{domain.LangRU, domain.DecisionStatus{State: "expired", At: at},
			"Запрос решения истёк 2026-12-17 10:05 UTC: никто не ответил вовремя."},
		{domain.LangEN, domain.DecisionStatus{State: "cancelled", At: at},
			"The decision request was cancelled at 2026-12-17 10:05 UTC: the step no longer waits for it."},
		{domain.LangRU, domain.DecisionStatus{State: "cancelled", At: at},
			"Запрос решения отменён 2026-12-17 10:05 UTC: шаг его больше не ждёт."},
	} {
		got := domain.DecisionClosedText(c.l, "Fix\n• question", c.s)
		if got != "Fix\n• question\n\n"+c.want {
			t.Errorf("%s %s: %q", c.l, c.s.State, got)
		}
	}
	long := domain.DecisionClosedText(domain.LangEN, strings.Repeat("x", 5000), domain.DecisionStatus{State: "expired", At: at})
	if n := len([]rune(long)); n > 4096 || !strings.HasSuffix(long, "nobody answered in time.") {
		t.Fatalf("%d runes", n)
	}
}
