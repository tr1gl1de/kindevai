package app_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type memNotice struct {
	n          domain.TaskNotice
	state      app.NoticeState
	messageKey string
	at         time.Time
}

type memNotices struct {
	mu   sync.Mutex
	rows []memNotice
}

func (m *memNotices) AddTaskNotice(_ context.Context, n domain.TaskNotice) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.n.Key == n.Key {
			return nil
		}
	}
	n.ID = int64(len(m.rows) + 1)
	m.rows = append(m.rows, memNotice{n: n, state: app.NoticePending, at: n.CreatedAt})
	return nil
}

func (m *memNotices) PendingTaskNotices(_ context.Context, limit int) ([]domain.TaskNotice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.TaskNotice
	for _, r := range m.rows {
		if r.state == app.NoticePending && len(out) < limit {
			out = append(out, r.n)
		}
	}
	return out, nil
}

func (m *memNotices) FoldedTaskNotices(context.Context) (map[string][]domain.TaskNotice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]domain.TaskNotice{}
	for _, r := range m.rows {
		if r.state == app.NoticeFolded {
			out[r.n.UserID] = append(out[r.n.UserID], r.n)
		}
	}
	return out, nil
}

func (m *memNotices) TaskMessagesSince(_ context.Context, u string, since time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := map[string]bool{}
	for _, r := range m.rows {
		if r.n.UserID == u && r.state == app.NoticeSent && !r.at.Before(since) {
			keys[r.messageKey] = true
		}
	}
	return len(keys), nil
}

func (m *memNotices) MarkTaskNotices(_ context.Context, ids []int64, st app.NoticeState, key string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if slices.Contains(ids, m.rows[i].n.ID) {
			m.rows[i].state, m.rows[i].messageKey, m.rows[i].at = st, key, at
		}
	}
	return nil
}

func (m *memNotices) DeleteTaskNotices(_ context.Context, before time.Time, limit int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	m.rows = slices.DeleteFunc(m.rows, func(r memNotice) bool {
		del := (r.state == app.NoticeSent || r.state == app.NoticeDropped) && r.at.Before(before) && n < int64(limit)
		if del {
			n++
		}
		return del
	})
	return n, nil
}

func (f fixture) flushAfterWindow(t *testing.T) int {
	t.Helper()
	f.clock.add(domain.GroupWindow)
	n, err := f.svc.FlushTaskNotices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func event(task string, seq string, ev domain.TaskEvent) app.TaskEventRequest {
	return app.TaskEventRequest{Key: "task/" + task + "/" + string(ev.Kind) + "/" + seq, TaskID: task, ProjectID: "p1",
		Title: "Fix login", CreatedBy: "member", Event: ev}
}

// KIN-144 AC: events of one task within the window become one message per recipient, latest first; a redelivered
// event and a repeated flush send nothing twice.
func TestTaskEventsGroupWithinTheWindow(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	pr := event("T1", "1", domain.TaskEvent{Kind: domain.TaskEventPROpened, PullRequest: 12})
	for _, e := range []app.TaskEventRequest{pr, pr} {
		if err := f.svc.NotifyTaskEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	f.clock.add(30 * time.Second)
	if n, err := f.svc.FlushTaskNotices(ctx); err != nil || n != 0 {
		t.Fatalf("flushed inside the window: %d, %v", n, err)
	}
	if err := f.svc.NotifyTaskEvent(ctx, event("T1", "v9", domain.TaskEvent{Kind: domain.TaskEventMerged})); err != nil {
		t.Fatal(err)
	}
	f.clock.add(30 * time.Second)
	if n, err := f.svc.FlushTaskNotices(ctx); err != nil || n != 1 {
		t.Fatalf("flush = %d, %v; want one message", n, err)
	}
	if n, err := f.svc.FlushTaskNotices(ctx); err != nil || n != 0 {
		t.Fatalf("second flush = %d, %v", n, err)
	}
	sent := f.out.sent(t)
	if len(sent) != 1 {
		t.Fatalf("sent = %+v", sent)
	}
	m := sent[0]
	if m.StartParam != "work_T1" || m.Button != "Open task" || strings.Index(m.Text, "Merged") > strings.Index(m.Text, "#12") ||
		!strings.Contains(m.Text, "Fix login") || !strings.Contains(m.Text, "Shop") {
		t.Fatalf("message = %+v", m)
	}
	if m.WebURL != "" {
		t.Fatalf("web link without a public URL: %+v", m)
	}
}

// KIN-144 AC: at most RateLimit messages per user in RateWindow; the rest become one "and N more" digest with a
// link to the task list, sent once the window has room again.
func TestTaskEventsRateCapFoldsIntoADigest(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	f.svc.PublicURL = "https://ai.example.com"
	for i := range domain.RateLimit + 3 {
		task := "T" + string(rune('a'+i))
		if err := f.svc.NotifyTaskEvent(ctx, event(task, "1", domain.TaskEvent{Kind: domain.TaskEventCompleted})); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.flushAfterWindow(t); n != domain.RateLimit {
		t.Fatalf("first flush sent %d", n)
	}
	if n := f.flushAfterWindow(t); n != 0 {
		t.Fatalf("digest sent inside the rate window: %d", n)
	}
	f.clock.add(domain.RateWindow)
	if n, err := f.svc.FlushTaskNotices(ctx); err != nil || n != 1 {
		t.Fatalf("digest flush = %d, %v", n, err)
	}
	sent := f.out.sent(t)
	d := sent[len(sent)-1]
	if !strings.Contains(d.Text, "3 more") || d.StartParam != "tasks_all" || d.Button != "Open tasks" ||
		d.WebURL != "https://ai.example.com/tasks" || d.WebButton != "Open in browser" {
		t.Fatalf("digest = %+v", d)
	}
	if first := sent[0]; first.WebURL != "https://ai.example.com/tasks/Ta" || first.WebButton != "Open in browser" {
		t.Fatalf("task web link = %+v", first)
	}
	if n, _ := f.svc.FlushTaskNotices(ctx); n != 0 {
		t.Fatalf("digest sent twice: %d", n)
	}
}

// Review: folded notices are checked again before the digest: a project muted since then is not counted.
func TestDigestRechecksFoldedNotices(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	for i := range domain.RateLimit + 2 {
		if err := f.svc.NotifyTaskEvent(ctx, event("T"+string(rune('a'+i)), "1", domain.TaskEvent{Kind: domain.TaskEventFailed})); err != nil {
			t.Fatal(err)
		}
	}
	f.flushAfterWindow(t)
	if _, err := f.svc.SavePreferences(ctx, owner, "en", nil, &[]string{"p1"}); err != nil {
		t.Fatal(err)
	}
	f.clock.add(domain.RateWindow)
	if n, err := f.svc.FlushTaskNotices(ctx); err != nil || n != 0 {
		t.Fatalf("digest of muted updates = %d, %v", n, err)
	}
}

// Review: a project the user left stays in their muted list; saving other settings does not fail on it.
func TestMutedProjectTheUserLeftIsKept(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if _, err := f.svc.SavePreferences(ctx, member, "en", nil, &[]string{"p1"}); err != nil {
		t.Fatal(err)
	}
	f.svc.Projects = fakeProjects{} // the member left p1
	if v, err := f.svc.SavePreferences(ctx, member, "ru", nil, &[]string{"p1"}); err != nil || !v.Preferences.Muted("p1") {
		t.Fatalf("save with a stale mute = %+v, %v", v, err)
	}
}

// KIN-144 AC: a muted project gets no task events and no non-critical alerts; approvals and critical alerts go
// through. Only projects the user belongs to may be muted; omitting the list keeps it.
func TestMutedProjects(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100, "member": 300}}
	var ve *domain.ValidationError
	if _, err := f.svc.SavePreferences(ctx, member, "en", nil, &[]string{"p2"}); !errors.As(err, &ve) || ve.Code != "not_member" {
		t.Fatalf("muting a foreign project: %v", err)
	}
	v, err := f.svc.SavePreferences(ctx, owner, "en", nil, &[]string{"p1"})
	if err != nil || !v.Preferences.Muted("p1") {
		t.Fatalf("mute = %+v, %v", v, err)
	}
	if v, err = f.svc.SavePreferences(ctx, owner, "ru", nil, nil); err != nil || !v.Preferences.Muted("p1") {
		t.Fatalf("omitted list dropped the mute: %+v, %v", v, err)
	}
	if err := f.svc.NotifyTaskEvent(ctx, event("T1", "v2", domain.TaskEvent{Kind: domain.TaskEventBlocked, Reason: "runner"})); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	for _, p := range f.out.sent(t) {
		if p.ChatID == 100 {
			t.Fatalf("muted owner notified: %+v", p)
		}
	}
	if got := len(f.out.sent(t)); got != 1 {
		t.Fatalf("member not notified: %d", got)
	}
	f.out.msgs = nil
	warn := domain.Occurrence{Kind: domain.KindTaskBlocked, Severity: domain.SeverityWarning, DedupKey: "task/T1/blocked",
		Subject: "T1", ProjectID: "p1"}
	if err := f.svc.Raise(ctx, "e1", warn); err != nil {
		t.Fatal(err)
	}
	for _, p := range f.out.sent(t) {
		if p.ChatID == 100 {
			t.Fatalf("muted owner got a warning alert: %+v", p)
		}
	}
	f.out.msgs = nil
	crit := warn
	crit.Severity, crit.DedupKey = domain.SeverityCritical, "task/T9/blocked"
	if err := f.svc.Raise(ctx, "e2", crit); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.out.sent(t), func(p app.SendPayload) bool { return p.ChatID == 100 }) {
		t.Fatal("critical alert muted")
	}
	f.out.msgs = nil
	if err := f.svc.NotifyApproval(ctx, app.ApprovalRequest{ApprovalID: "AP1", ProjectID: "p1", TaskID: "T1"}); err != nil {
		t.Fatal(err)
	}
	if len(f.out.sent(t)) != 1 {
		t.Fatal("approval muted")
	}
}

// KIN-144 AC: membership and settings are checked again when the grouped message goes out.
func TestTaskEventsRecheckRecipientsAtDelivery(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100, "admin": 200, "member": 300}}
	if err := f.svc.NotifyTaskEvent(ctx, event("T1", "v3", domain.TaskEvent{Kind: domain.TaskEventAwaitingApproval, Revision: 2})); err != nil {
		t.Fatal(err)
	}
	// The member leaves the project and the admin turns the type off before the window ends.
	f.svc.Projects = fakeProjects{members: map[string][]string{"p1": {"admin"}}, admins: map[string][]string{"p1": {"admin"}}}
	if _, err := f.svc.SavePreferences(ctx, admin, "en", []domain.NotificationType{domain.NotifyTaskNeedsInput}, nil); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 100 || !strings.Contains(sent[0].Text, "Plan version 2") {
		t.Fatalf("sent = %+v", sent)
	}
}

// KIN-144 AC: an AI answer in the plan chat goes only to the discussion's participants who still see the project,
// in their language.
func TestPlanAnswerReachesParticipantsOnly(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"},
		chats: map[string]int64{"owner": 100, "admin": 200, "member": 300, "alien": 400}}
	if _, err := f.svc.SavePreferences(ctx, admin, "ru", nil, nil); err != nil {
		t.Fatal(err)
	}
	e := event("T1", "ans1", domain.TaskEvent{Kind: domain.TaskEventPlanAnswer})
	e.Participants = []string{"admin", "alien"}
	if err := f.svc.NotifyTaskEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 200 || !strings.Contains(sent[0].Text, "обсуждении плана") || sent[0].Button != "Открыть задачу" {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestNotifyTaskEventValidates(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ok := event("T1", "1", domain.TaskEvent{Kind: domain.TaskEventMerged})
	bad := []func(*app.TaskEventRequest){
		func(e *app.TaskEventRequest) { e.Key = "" },
		func(e *app.TaskEventRequest) { e.TaskID = "" },
		func(e *app.TaskEventRequest) { e.ProjectID = "" },
		func(e *app.TaskEventRequest) { e.Event.Kind = "nope" },
		func(e *app.TaskEventRequest) { e.Participants = make([]string, app.MaxParticipants+1) },
	}
	for i, mut := range bad {
		e := ok
		mut(&e)
		var ve *domain.ValidationError
		if err := f.svc.NotifyTaskEvent(t.Context(), e); !errors.As(err, &ve) {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
	gone := ok
	gone.ProjectID = "deleted"
	if err := f.svc.NotifyTaskEvent(t.Context(), gone); err != nil {
		t.Fatalf("deleted project: %v", err)
	}
}

func TestPurgeTaskNotices(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	if err := f.svc.NotifyTaskEvent(t.Context(), event("T1", "1", domain.TaskEvent{Kind: domain.TaskEventMerged})); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	if n, err := f.svc.PurgeTaskNotices(t.Context()); err != nil || n != 0 {
		t.Fatalf("purged a fresh notice: %d, %v", n, err)
	}
	f.clock.add(app.NoticeRetention + time.Second)
	if n, err := f.svc.PurgeTaskNotices(t.Context()); err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
}

// KIN-482 AC: a decision that waits reaches the task's owners as one Telegram message with the question and a button
// that opens the task (Mini App) and its page in the browser.
func TestADecisionNoticeLinksToTheTask(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	f.svc.PublicURL = "https://ai.example.com"
	if err := f.svc.NotifyTaskEvent(t.Context(), event("T1", "dec1", domain.TaskEvent{Kind: domain.TaskEventDecision,
		Question: "SQLite or files?"})); err != nil {
		t.Fatal(err)
	}
	if n := f.flushAfterWindow(t); n != 1 {
		t.Fatalf("sent %d", n)
	}
	m := f.out.sent(t)[0]
	if !strings.Contains(m.Text, "waits for your answer") || !strings.Contains(m.Text, "SQLite or files?") ||
		m.StartParam != "work_T1" || m.WebURL != "https://ai.example.com/tasks/T1" {
		t.Fatalf("message %+v", m)
	}
}

// KIN-482 review: a decision reaches only who may answer it: the Owners, the project's admins and the participant the
// workflow names (the member who started the task while they may start agents), never a creator it does not name.
func TestADecisionNoticeReachesOnlyWhoMayAnswer(t *testing.T) {
	t.Parallel()
	for _, named := range []bool{false, true} {
		f := newFixture()
		f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100, "admin": 200, "member": 300}}
		e := event("T1", "dec1", domain.TaskEvent{Kind: domain.TaskEventDecision, Question: "q"})
		if named {
			e.Participants = []string{"member"}
		}
		if err := f.svc.NotifyTaskEvent(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		f.flushAfterWindow(t)
		var chats []int64
		for _, m := range f.out.sent(t) {
			chats = append(chats, m.ChatID)
		}
		slices.Sort(chats)
		want := []int64{100, 200}
		if named {
			want = append(want, 300)
		}
		if !slices.Equal(chats, want) {
			t.Fatalf("named %v: chats %v, want %v", named, chats, want)
		}
	}
}

// KIN-575 AC1: a message opens the place its news is in: an answer in the plan chat opens the chat, every other
// event the task page. In a group the last event decides, but an open decision comes first.
func TestATaskNoticeOpensTheRightPlace(t *testing.T) {
	t.Parallel()
	ev := func(k domain.TaskEventKind) domain.TaskEvent {
		return domain.TaskEvent{Kind: k, Question: "SQLite or files?"}
	}
	cases := []struct {
		name   string
		events []domain.TaskEventKind
		chat   bool
	}{
		{name: "plan answer", events: []domain.TaskEventKind{domain.TaskEventPlanAnswer}, chat: true},
		{name: "plan answer last", events: []domain.TaskEventKind{domain.TaskEventMerged, domain.TaskEventPlanAnswer}, chat: true},
		{name: "plan answer then merged", events: []domain.TaskEventKind{domain.TaskEventPlanAnswer, domain.TaskEventMerged}},
		{name: "decision then plan answer", events: []domain.TaskEventKind{domain.TaskEventDecision, domain.TaskEventPlanAnswer}},
	}
	for _, k := range []domain.TaskEventKind{domain.TaskEventDecision, domain.TaskEventAwaitingApproval, domain.TaskEventFailed,
		domain.TaskEventCompleted, domain.TaskEventMerged, domain.TaskEventBlocked, domain.TaskEventPROpened, domain.TaskEventArtifacts,
		domain.TaskEventReleasePR, domain.TaskEventReleasePRFailed, domain.TaskEventConflictResolved, domain.TaskEventConflictStopped} {
		cases = append(cases, struct {
			name   string
			events []domain.TaskEventKind
			chat   bool
		}{name: string(k), events: []domain.TaskEventKind{k}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture()
			f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
			f.svc.PublicURL = "https://ai.example.com"
			for i, k := range tc.events {
				e := event("T1", strconv.Itoa(i), ev(k))
				e.Participants = []string{"owner"} // who a plan answer reaches
				if err := f.svc.NotifyTaskEvent(t.Context(), e); err != nil {
					t.Fatal(err)
				}
			}
			if n := f.flushAfterWindow(t); n != 1 {
				t.Fatalf("sent %d", n)
			}
			param, web := "work_T1", "https://ai.example.com/tasks/T1"
			if tc.chat {
				param, web = "task_T1", "https://ai.example.com/tasks/T1#chat"
			}
			if m := f.out.sent(t)[0]; m.StartParam != param || m.WebURL != web {
				t.Fatalf("param %q, web %q; want %q, %q", m.StartParam, m.WebURL, param, web)
			}
		})
	}
}
