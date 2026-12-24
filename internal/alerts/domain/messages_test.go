package domain_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// AC: notifications in the user's language, without secrets (only the fields listed in the message).
func TestRenderAlertInUserLanguage(t *testing.T) {
	t.Parallel()
	a, _ := domain.NewAlert("a1", domain.Occurrence{Kind: domain.KindStorageLevel, Severity: domain.SeverityCritical,
		DedupKey: "storage/m1/data", Subject: "m1/data",
		Details: map[string]string{"usedPercent": "96", "token": "ghp_secret"}}, t0)
	en, ru := domain.RenderAlert(domain.LangEN, a), domain.RenderAlert(domain.LangRU, a)
	if !strings.Contains(en, "Disk") || !strings.Contains(en, "96%") || !strings.Contains(en, "m1/data") {
		t.Fatalf("en = %q", en)
	}
	if !strings.Contains(ru, "Диск") || !strings.Contains(ru, "96%") {
		t.Fatalf("ru = %q", ru)
	}
	if strings.Contains(en+ru, "ghp_secret") {
		t.Fatal("unlisted detail leaked into the message")
	}
	r, _ := domain.NewAlert("a2", occ(domain.SeverityWarning), t0)
	if got := domain.RenderAlert(domain.LangRU, r); !strings.Contains(got, "недоступна") || !strings.Contains(got, "r1") {
		t.Fatalf("runner ru = %q", got)
	}
	if domain.ButtonLabel(domain.LangRU, domain.NotifyApprovalRequested) == domain.ButtonLabel(domain.LangEN, domain.NotifyApprovalRequested) {
		t.Fatal("button label not translated")
	}
}

// Review: free-form values are clipped and stripped of control characters, so a long reason cannot exceed
// Telegram's message limit and turn the notification into a permanent 400.
func TestRenderApprovalClipsValues(t *testing.T) {
	t.Parallel()
	got := domain.RenderApproval(domain.LangEN, domain.ApprovalNotice{TaskID: "t1", Reason: strings.Repeat("x", 10_000) + "\n\x00"})
	if len([]rune(got)) > 600 || strings.ContainsRune(got, 0) {
		t.Fatalf("len %d", len([]rune(got)))
	}
}

func TestRenderApproval(t *testing.T) {
	t.Parallel()
	n := domain.ApprovalNotice{ApprovalID: "ap1", TaskID: "t1", Project: "Shop", Risk: "L2", Reason: "execute"}
	en := domain.RenderApproval(domain.LangEN, n)
	if !strings.Contains(en, "Shop") || !strings.Contains(en, "L2") || !strings.Contains(en, "t1") {
		t.Fatalf("en = %q", en)
	}
	if ru := domain.RenderApproval(domain.LangRU, n); !strings.Contains(ru, "одобрение") {
		t.Fatalf("ru = %q", ru)
	}
}

// KIN-106: a pending integrate_dev approval says the verified work waits for the merge into dev, in both languages.
func TestRenderMergeApproval(t *testing.T) {
	t.Parallel()
	n := domain.ApprovalNotice{ApprovalID: "ap1", TaskID: "t1", Project: "Shop", Risk: "L2", Reason: "plan",
		Scope: "integrate_dev"}
	if en := domain.RenderApproval(domain.LangEN, n); !strings.Contains(en, "merge into dev") || !strings.Contains(en, "Shop") {
		t.Fatalf("en = %q", en)
	}
	if ru := domain.RenderApproval(domain.LangRU, n); !strings.Contains(ru, "слияние в dev") || !strings.Contains(ru, "t1") {
		t.Fatalf("ru = %q", ru)
	}
}

// KIN-389: the approval of a conflict resolution says that the agent resolved a conflict, in both languages.
func TestRenderConflictResolutionApproval(t *testing.T) {
	t.Parallel()
	n := domain.ApprovalNotice{ApprovalID: "ap1", TaskID: "t1", Project: "Shop", Risk: "L1", Reason: "conflict_resolved",
		Scope: "integrate_dev"}
	if en := domain.RenderApproval(domain.LangEN, n); !strings.Contains(en, "resolved a merge conflict") || !strings.Contains(en, "t1") {
		t.Fatalf("en = %q", en)
	}
	if ru := domain.RenderApproval(domain.LangRU, n); !strings.Contains(ru, "разрешил конфликт") || !strings.Contains(ru, "Shop") {
		t.Fatalf("ru = %q", ru)
	}
}

// KIN-60: every new source has its own text in both languages, built only from the listed fields.
func TestRenderAlertNewSources(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind    domain.Kind
		subject string
		details map[string]string
		en, ru  string
	}{
		{domain.KindEgressCheckFailed, "r1", map[string]string{"code": "egress_ip_mismatch"}, "public address check failed", "проверка исходящего трафика"},
		{domain.KindCIFailed, "acme/shop#7", map[string]string{"conclusion": "failure"}, "CI failed", "CI не прошёл"},
		{domain.KindIntegrationCircuitOpen, "youtrack", nil, "suspended", "приостановлены"},
		{domain.KindTaskBlocked, "t1", map[string]string{"reason": "runner"}, "Task t1 waits: no machine is available", "Задача t1 ждёт: нет доступной машины"},
		{domain.KindYouTrackWriteFailed, "KIN-7", map[string]string{"code": "unauthorized"}, "YouTrack write-back", "в YouTrack"},
		{domain.KindOwnerRecovered, "owner", nil, "recovered from the host shell", "восстановлена из консоли хоста"},
		{domain.KindTerminalOpened, "r1", map[string]string{"login": "max"}, "Terminal opened on r1 by max", "Открыт терминал на r1 пользователем max"},
		{domain.KindPasskeyCloneSuspected, "alice", map[string]string{"name": "MacBook"}, `Passkey "MacBook" of alice may be cloned`, "«MacBook» пользователя alice, возможно, скопирован"},
		{domain.KindArtifactTelegramFailed, "Fix login", map[string]string{"files": "2"}, `Telegram did not deliver 2 returned files of task "Fix login"`, "Telegram не доставил файлы задачи «Fix login» (2)"},
	}
	for _, c := range cases {
		a, err := domain.NewAlert("a", domain.Occurrence{Kind: c.kind, Severity: domain.SeverityWarning, DedupKey: "k",
			Subject: c.subject, Details: c.details}, t0)
		if err != nil {
			t.Fatal(err)
		}
		en, ru := domain.RenderAlert(domain.LangEN, a), domain.RenderAlert(domain.LangRU, a)
		if !strings.Contains(en, c.en) || !strings.Contains(en, c.subject) {
			t.Errorf("%s en = %q", c.kind, en)
		}
		if !strings.Contains(ru, c.ru) || !strings.Contains(ru, c.subject) {
			t.Errorf("%s ru = %q", c.kind, ru)
		}
	}
}

// KIN-142: the CLI usage alerts name the CLI, the runner, the window and the reset in both languages.
func TestRenderCLIUsage(t *testing.T) {
	t.Parallel()
	d := map[string]string{"runnerId": "r1", "cli": "claude", "window": "five_hour", "resetsAt": "2026-12-07T17:00:00Z", "usedPercent": "92"}
	hit, _ := domain.NewAlert("a1", domain.Occurrence{Kind: domain.KindCLIUsageLimitHit, Severity: domain.SeverityWarning,
		DedupKey: "k", Subject: "claude @ r1", Details: d}, t0)
	high, _ := domain.NewAlert("a2", domain.Occurrence{Kind: domain.KindCLIUsageHigh, Severity: domain.SeverityInfo,
		DedupKey: "k2", Subject: "claude @ r1", Details: d}, t0)
	for _, c := range []struct {
		a      domain.Alert
		en, ru string
	}{
		{hit, "claude on machine r1 has used up its five_hour limit window until 2026-12-07T17:00:00Z", "claude на машине r1 исчерпал окно лимита five_hour"},
		{high, "has used 92% of its five_hour limit window", "израсходовал 92% окна лимита five_hour"},
	} {
		if en := domain.RenderAlert(domain.LangEN, c.a); !strings.Contains(en, c.en) {
			t.Errorf("en = %q", en)
		}
		if ru := domain.RenderAlert(domain.LangRU, c.a); !strings.Contains(ru, c.ru) {
			t.Errorf("ru = %q", ru)
		}
	}
}

// KIN-59: the runner output storage alert in both languages.
func TestRenderRunnerOutputFull(t *testing.T) {
	t.Parallel()
	a, _ := domain.NewAlert("a1", domain.Occurrence{Kind: domain.KindRunnerOutputFull, Severity: domain.SeverityWarning,
		DedupKey: "runner-output/full", Subject: "control-plane", Details: map[string]string{"limitBytes": "1073741824", "limitMiB": "1024"}}, t0)
	en, ru := domain.RenderAlert(domain.LangEN, a), domain.RenderAlert(domain.LangRU, a)
	if !strings.Contains(en, "Storage for agent output is full (1024 MiB)") || !strings.Contains(ru, "Хранилище вывода агентов заполнено (1024 МиБ)") {
		t.Fatalf("en = %q, ru = %q", en, ru)
	}
}

// KIN-83: a held CLI's message names the CLI and the runner and tells the Owner what to do, in EN and RU.
func TestRenderCLIHeld(t *testing.T) {
	t.Parallel()
	cases := []struct {
		cause, parked string
		en, ru        []string
	}{
		{"auth", "false", []string{"claude is logged out on machine r1", "Log in to claude on machine r1", "3 times in a row"},
			[]string{"claude на машине r1 не авторизован", "Войдите в claude на машине r1", "3 раз подряд"}},
		{"billing", "true", []string{"refused by its subscription or billing", "Automatic retries have stopped"},
			[]string{"подписка или оплата", "Автоматические повторы остановлены"}},
		{"rate_limit", "false", []string{"keeps hitting its usage limit", "choose another AI program"}, []string{"упирается в лимит"}},
	}
	for _, c := range cases {
		a, err := domain.NewAlert("a", domain.Occurrence{Kind: domain.KindCLIHeld, Severity: domain.SeverityCritical,
			DedupKey: "cli/r1/claude", Subject: "claude @ r1", Details: map[string]string{"runnerId": "r1", "agent": "claude",
				"cause": c.cause, "strikes": "3", "parked": c.parked}}, t0)
		if err != nil {
			t.Fatal(err)
		}
		en, ru := domain.RenderAlert(domain.LangEN, a), domain.RenderAlert(domain.LangRU, a)
		for _, w := range c.en {
			if !strings.Contains(en, w) || !strings.HasPrefix(en, "Critical: ") {
				t.Errorf("%s en = %q, want %q", c.cause, en, w)
			}
		}
		for _, w := range c.ru {
			if !strings.Contains(ru, w) {
				t.Errorf("%s ru = %q, want %q", c.cause, ru, w)
			}
		}
	}
}
