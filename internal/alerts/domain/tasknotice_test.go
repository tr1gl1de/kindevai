package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// KIN-144: every lifecycle event maps to the preference type that silences it.
func TestTaskEventTypes(t *testing.T) {
	t.Parallel()
	cases := map[domain.TaskEventKind]domain.NotificationType{
		domain.TaskEventCompleted:        domain.NotifyTaskFinished,
		domain.TaskEventFailed:           domain.NotifyTaskFinished,
		domain.TaskEventPROpened:         domain.NotifyTaskPROpened,
		domain.TaskEventMerged:           domain.NotifyTaskMerged,
		domain.TaskEventAwaitingApproval: domain.NotifyTaskNeedsInput,
		domain.TaskEventPlanAnswer:       domain.NotifyTaskNeedsInput,
		domain.TaskEventBlocked:          domain.NotifyTaskBlocked,
		domain.TaskEventReleasePR:        domain.NotifyTaskPROpened,
		domain.TaskEventReleasePRFailed:  domain.NotifyTaskPROpened,
		domain.TaskEventArtifacts:        domain.NotifyArtifactReturned,
		domain.TaskEventConflictResolved: domain.NotifyTaskPROpened,
		domain.TaskEventConflictStopped:  domain.NotifyTaskBlocked,
	}
	for k, want := range cases {
		if got, ok := k.Type(); !ok || got != want {
			t.Errorf("%s: type = %q, %v; want %q", k, got, ok, want)
		}
	}
	if _, ok := domain.TaskEventKind("nope").Type(); ok {
		t.Fatal("unknown kind has a type")
	}
	for _, typ := range []domain.NotificationType{domain.NotifyTaskPROpened, domain.NotifyTaskMerged,
		domain.NotifyTaskNeedsInput, domain.NotifyTaskBlocked, domain.NotifyArtifactReturned} {
		if !domain.DefaultPreferences("u").Wants(typ) {
			t.Errorf("%s is off by default", typ)
		}
	}
}

// KIN-144: a muted project silences its task events; only valid ids are kept, once.
func TestPreferencesMutedProjects(t *testing.T) {
	t.Parallel()
	p, err := domain.NewPreferences("u", "ru", nil, []string{"p1", "p2", "p1"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Muted("p1") || !p.Muted("p2") || p.Muted("p3") || p.Muted("") {
		t.Fatalf("muted = %v", p.MutedProjects)
	}
	if len(p.MutedProjects) != 2 {
		t.Fatalf("duplicates kept: %v", p.MutedProjects)
	}
	var ve *domain.ValidationError
	if _, err := domain.NewPreferences("u", "en", nil, []string{""}); !errors.As(err, &ve) || ve.Field != "mutedProjects" {
		t.Fatalf("empty id: %v", err)
	}
	many := make([]string, domain.MaxMutedProjects+1)
	for i := range many {
		many[i] = "p" + strings.Repeat("x", i+1)
	}
	if _, err := domain.NewPreferences("u", "en", nil, many); !errors.As(err, &ve) || ve.Code != "too_many" {
		t.Fatalf("too many: %v", err)
	}
}

// KIN-144: one message per group lists the events latest first, in the recipient's language, with the title and
// the project clipped and stripped of control characters; no free text from the event reaches the chat.
func TestRenderTaskEvents(t *testing.T) {
	t.Parallel()
	events := []domain.TaskEvent{ // oldest first, as stored
		{Kind: domain.TaskEventPROpened, PullRequest: 12},
		{Kind: domain.TaskEventMerged},
	}
	en := domain.RenderTaskEvents(domain.LangEN, "Fix login", "Shop", events)
	if !strings.Contains(en, "Fix login") || !strings.Contains(en, "Shop") || !strings.Contains(en, "#12") {
		t.Fatalf("en = %q", en)
	}
	if strings.Index(en, "Merged") > strings.Index(en, "#12") {
		t.Fatalf("latest event is not first: %q", en)
	}
	ru := domain.RenderTaskEvents(domain.LangRU, "Fix login", "Shop", events)
	if !strings.Contains(ru, "dev") || !strings.Contains(ru, "Проект: Shop") || !strings.Contains(ru, "#12") {
		t.Fatalf("ru = %q", ru)
	}
	long := domain.RenderTaskEvents(domain.LangEN, strings.Repeat("x", 10_000)+"\n\x00", "P",
		[]domain.TaskEvent{{Kind: domain.TaskEventCompleted}})
	if len([]rune(long)) > 400 || strings.ContainsRune(long, 0) {
		t.Fatalf("title not clipped: %d runes", len([]rune(long)))
	}
}

func TestRenderTaskEventLines(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ev     domain.TaskEvent
		en, ru string
	}{
		{domain.TaskEvent{Kind: domain.TaskEventCompleted}, "Task completed", "Задача выполнена"},
		{domain.TaskEvent{Kind: domain.TaskEventFailed}, "Task failed", "Не получилось"},
		{domain.TaskEvent{Kind: domain.TaskEventPROpened, PullRequest: 7}, "Pull request #7 opened", "пул-реквест #7"},
		{domain.TaskEvent{Kind: domain.TaskEventMerged}, "Merged into dev", "Слито в dev"},
		{domain.TaskEvent{Kind: domain.TaskEventMerged, PullRequest: 12}, "pull request #12", "пул-реквест #12"}, // KIN-541
		{domain.TaskEvent{Kind: domain.TaskEventAwaitingApproval, Revision: 3}, "Plan version 3", "Версия плана 3"},
		{domain.TaskEvent{Kind: domain.TaskEventPlanAnswer}, "plan discussion", "обсуждении плана"},
		{domain.TaskEvent{Kind: domain.TaskEventBlocked, Reason: "cli_limit"}, "The task waits: the AI program hit its usage limit", "Задача ждёт: программа ИИ исчерпала лимит"},
		{domain.TaskEvent{Kind: domain.TaskEventBlocked, Reason: "ci"}, "The task waits for a person: CI", "Задача ждёт человека: не прошёл CI"}, // KIN-590: it does not end by itself
		{domain.TaskEvent{Kind: domain.TaskEventBlocked, Reason: "decision"}, "for a person: the agent asked a question", "ждёт человека: агент задал вопрос"},
		{domain.TaskEvent{Kind: domain.TaskEventBlocked, Reason: "free text from the CLI: token=abc"}, "has stopped and waits", "остановилась и ждёт"},
		{domain.TaskEvent{Kind: domain.TaskEventArtifacts, Count: 2, Names: []string{"report.md", "data.zip"}},
			"2 files: report.md, data.zip", "2: report.md, data.zip"},
		{domain.TaskEvent{Kind: domain.TaskEventConflictResolved, PullRequest: 9, Count: 1, Names: []string{"src/a.go"}},
			"resolved the conflict, ran the tests", "разрешил конфликт"},
		{domain.TaskEvent{Kind: domain.TaskEventConflictStopped, Reason: "protected"}, "protected, generated or binary", "защищённые"},
		{domain.TaskEvent{Kind: domain.TaskEventConflictStopped, Reason: "token=abc"}, "could not resolve it", "не смог"},
	}
	for _, c := range cases {
		en := domain.RenderTaskEvents(domain.LangEN, "T", "P", []domain.TaskEvent{c.ev})
		ru := domain.RenderTaskEvents(domain.LangRU, "T", "P", []domain.TaskEvent{c.ev})
		if !strings.Contains(en, c.en) || !strings.Contains(ru, c.ru) {
			t.Errorf("%s: en = %q, ru = %q", c.ev.Kind, en, ru)
		}
		if strings.Contains(en+ru, "token=abc") {
			t.Errorf("free text reached the chat: %q", en)
		}
	}
	many := domain.TaskEvent{Kind: domain.TaskEventArtifacts, Count: 9,
		Names: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}}
	got := domain.RenderTaskEvents(domain.LangEN, "T", "P", []domain.TaskEvent{many})
	if !strings.Contains(got, "9 files") || strings.Contains(got, "f, g") || !strings.Contains(got, "…") {
		t.Fatalf("artifact names not capped: %q", got)
	}
}

func TestRenderDigestAndButtons(t *testing.T) {
	t.Parallel()
	if got := domain.RenderDigest(domain.LangEN, 7); !strings.Contains(got, "7 more") {
		t.Fatalf("en digest = %q", got)
	}
	if got := domain.RenderDigest(domain.LangRU, 7); !strings.Contains(got, "ещё 7") {
		t.Fatalf("ru digest = %q", got)
	}
	for _, typ := range []domain.NotificationType{domain.NotifyTaskFinished, domain.NotifyTaskMerged, domain.NotifyTaskBlocked} {
		if en, ru := domain.ButtonLabel(domain.LangEN, typ), domain.ButtonLabel(domain.LangRU, typ); en != "Open task" || ru != "Открыть задачу" {
			t.Fatalf("%s buttons = %q / %q", typ, en, ru)
		}
	}
	if en, ru := domain.WebButtonLabel(domain.LangEN), domain.WebButtonLabel(domain.LangRU); en != "Open in browser" || ru != "Открыть в браузере" {
		t.Fatalf("web buttons = %q / %q", en, ru)
	}
	if en, ru := domain.DigestButtonLabel(domain.LangEN), domain.DigestButtonLabel(domain.LangRU); en != "Open tasks" || ru != "Открыть задачи" {
		t.Fatalf("digest buttons = %q / %q", en, ru)
	}
}

func notice(id int64, user, task string, at time.Time) domain.TaskNotice {
	return domain.TaskNotice{ID: id, UserID: user, TaskID: task, CreatedAt: at, Event: domain.TaskEvent{Kind: domain.TaskEventBlocked}}
}

// KIN-144: notices group per user and task; a group is due once its first event is GroupWindow old.
func TestGroupNotices(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	gs := domain.GroupNotices([]domain.TaskNotice{
		notice(1, "u1", "T1", t0), notice(2, "u2", "T1", t0), notice(3, "u1", "T2", t0.Add(time.Second)),
		notice(4, "u1", "T1", t0.Add(50*time.Second)),
	})
	if len(gs) != 3 || gs[0].UserID != "u1" || gs[0].TaskID != "T1" || len(gs[0].Notices) != 2 {
		t.Fatalf("groups = %+v", gs)
	}
	if gs[0].Due(t0.Add(59 * time.Second)) {
		t.Fatal("due before the window ended")
	}
	if !gs[0].Due(t0.Add(domain.GroupWindow)) {
		t.Fatal("not due after the window")
	}
}

// KIN-144: at most RateLimit messages per user in RateWindow; further groups are folded and sent as one digest
// once the window has room again, before newer groups.
func TestPlanUserFlush(t *testing.T) {
	t.Parallel()
	t0 := time.Now()
	g := func(task string) domain.NoticeGroup {
		return domain.NoticeGroup{UserID: "u", TaskID: task, Notices: []domain.TaskNotice{notice(1, "u", task, t0)}}
	}
	p := domain.PlanUserFlush([]domain.NoticeGroup{g("a"), g("b"), g("c")}, domain.RateLimit-2, 0)
	if len(p.Send) != 2 || len(p.Fold) != 1 || p.Digest {
		t.Fatalf("plan at the cap = %+v", p)
	}
	p = domain.PlanUserFlush([]domain.NoticeGroup{g("a")}, domain.RateLimit-2, 5)
	if !p.Digest || len(p.Send) != 1 || len(p.Fold) != 0 {
		t.Fatalf("plan with room and a digest = %+v", p)
	}
	p = domain.PlanUserFlush([]domain.NoticeGroup{g("a")}, domain.RateLimit-1, 5)
	if !p.Digest || len(p.Send) != 0 || len(p.Fold) != 1 {
		t.Fatalf("digest takes the last slot = %+v", p)
	}
	p = domain.PlanUserFlush(nil, domain.RateLimit, 5)
	if p.Digest {
		t.Fatalf("digest beyond the cap = %+v", p)
	}
}

// KIN-291: the merge message names what nobody approved, from known codes only.
func TestMergedNamesWhatNobodyApproved(t *testing.T) {
	t.Parallel()
	ev := []domain.TaskEvent{{Kind: domain.TaskEventMerged, Auto: []string{"start", "merge", "<b>evil</b>"}}}
	en := domain.RenderTaskEvents(domain.LangEN, "Login", "Web", ev)
	if !strings.Contains(en, "Without your approval: the plan started, the merge into dev.") || strings.Contains(en, "evil") {
		t.Error(en)
	}
	if ru := domain.RenderTaskEvents(domain.LangRU, "Login", "Web", ev); !strings.Contains(ru, "Без вашего одобрения: запуск плана, слияние в dev.") {
		t.Error(ru)
	}
	if s := domain.RenderTaskEvents(domain.LangEN, "Login", "Web", []domain.TaskEvent{{Kind: domain.TaskEventMerged}}); strings.Contains(s, "Without") {
		t.Error(s)
	}
}

// KIN-390: a finished task's message says what was done in the agent's words: plain text, bounded, no links.
func TestFinishedTaskMessageCarriesTheSummary(t *testing.T) {
	t.Parallel()
	ev := domain.TaskEvent{Kind: domain.TaskEventMerged, Summary: "API: Список готов.\nUI: Показан\x00 на странице."}
	ru := domain.RenderTaskEvents(domain.LangRU, "Fix", "Shop", []domain.TaskEvent{ev})
	if !strings.Contains(ru, "Что сделано:\nAPI: Список готов.\nUI: Показан на странице.") {
		t.Fatalf("ru = %q", ru)
	}
	en := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventCompleted, Summary: "Done it."}})
	if !strings.Contains(en, "What was done:\nDone it.") {
		t.Fatalf("en = %q", en)
	}
	long := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventCompleted,
		Summary: strings.Repeat("я", 5000)}})
	if n := len([]rune(long)); n > 1200 {
		t.Fatalf("summary not clipped: %d runes", n)
	}
	// Grouped events: only the newest summary, and the message stays under Telegram's limit.
	var many []domain.TaskEvent
	for i := range 6 {
		many = append(many, domain.TaskEvent{Kind: domain.TaskEventCompleted, Summary: strings.Repeat(string(rune('a'+i)), 1000)})
	}
	grouped := domain.RenderTaskEvents(domain.LangRU, strings.Repeat("т", 500), "Shop", many)
	if n := len([]rune(grouped)); n > 4096 || strings.Count(grouped, "Что сделано") != 1 || !strings.Contains(grouped, "ffff") {
		t.Fatalf("grouped message: %d runes, %d summaries", n, strings.Count(grouped, "Что сделано"))
	}
	if got := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventFailed, Summary: "x"}}); strings.Contains(got, "What was done") {
		t.Fatalf("a failed task shows no summary: %q", got)
	}
}

// KIN-482 AC: a decision waiting for the owner is a "needs input" message that says to open the task; the agent's
// question is untrusted plain text: control and bidirectional characters dropped, links defanged, bounded.
func TestADecisionMessageShowsTheQuestionAsBoundedPlainText(t *testing.T) {
	t.Parallel()
	if typ, ok := domain.TaskEventDecision.Type(); !ok || typ != domain.NotifyTaskNeedsInput {
		t.Fatalf("type %q %v", typ, ok)
	}
	ev := domain.TaskEvent{Kind: domain.TaskEventDecision, Question: "Which store?\x00\u202e See evil.example/x or @someone_bot.\nSQLite or files?"}
	en := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{ev})
	if !strings.Contains(en, "The agent waits for your answer: open the task.\nQuestion:\nWhich store? See […] or […].\nSQLite or files?") {
		t.Fatalf("en = %q", en)
	}
	ru := domain.RenderTaskEvents(domain.LangRU, "Fix", "Shop", []domain.TaskEvent{ev})
	if !strings.Contains(ru, "Агент ждёт вашего ответа: откройте задачу.\nВопрос:\nWhich store?") {
		t.Fatalf("ru = %q", ru)
	}
	long := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventDecision,
		Question: strings.Repeat("я", 3000)}})
	if n := len([]rune(long)); n > 700 || !strings.HasSuffix(long, "…") {
		t.Fatalf("question not clipped: %d runes", n)
	}
	// KIN-482 review: a mention after any punctuation and a host with a Unicode name or TLD are defanged too.
	for in, want := range map[string]string{
		"Ask (@attacker_bot) now":       "Ask ([…]) now",
		"ping,@someone_bot":             "ping,[…]",
		"see пример.рф/x for it":        "see […] for it",
		"or https://пример.рф/a":        "or […]",
		"Version 1.5 is done, e.g. ok.": "Version 1.5 is done, e.g. ok.",
		"Готово, т.е. всё.":             "Готово, т.е. всё.",
	} {
		got := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventDecision, Question: in}})
		if !strings.HasSuffix(got, "Question:\n"+want) {
			t.Errorf("%q: %q", in, got)
		}
	}
	if none := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{{Kind: domain.TaskEventDecision}}); strings.Contains(none, "Question") {
		t.Fatalf("empty question: %q", none)
	}
}

// KIN-611: the message about a merge made on GitHub at another commit names both commits, and only commits.
func TestAMergeOfUncheckedCommitsIsToldInTheMessage(t *testing.T) {
	t.Parallel()
	ev := domain.TaskEvent{Kind: domain.TaskEventMerged, PullRequest: 12, Unchecked: []domain.UncheckedMerge{
		{PullRequest: 12, Checked: strings.Repeat("a", 40), Merged: strings.Repeat("b", 40)},
		{PullRequest: 13, Checked: strings.Repeat("a", 40), Merged: "https://evil.example"}}}
	for l, want := range map[domain.Language]string{
		domain.LangEN: "merged on GitHub at commit bbbbbbb. Kindevai checked aaaaaaa, not the commits after it.",
		domain.LangRU: "слит на GitHub на коммите bbbbbbb. Kindevai проверил aaaaaaa, коммиты после него не проверял.",
	} {
		got := domain.RenderTaskEvents(l, "Fix", "Shop", []domain.TaskEvent{ev})
		if !strings.Contains(got, want) || !strings.Contains(got, "#13") || strings.Contains(got, "evil") {
			t.Errorf("%s: %q", l, got)
		}
	}
	ev.Unchecked = nil
	if got := domain.RenderTaskEvents(domain.LangEN, "Fix", "Shop", []domain.TaskEvent{ev}); strings.Contains(got, "Kindevai checked") {
		t.Errorf("a checked merge: %q", got)
	}
}
