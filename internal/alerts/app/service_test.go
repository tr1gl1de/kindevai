package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type memRepo struct {
	mu       sync.Mutex
	alerts   []domain.Alert
	prefs    map[string]domain.Preferences
	analyses *memAnalyses
	resolved map[string]time.Time
}

func (r *memRepo) Active(_ context.Context, key string) (domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.alerts {
		if a.DedupKey == key && a.Active() {
			return a, nil
		}
	}
	return domain.Alert{}, domain.ErrNotFound
}

func (r *memRepo) Applied(_ context.Context, key, event string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.alerts {
		if a.DedupKey == key && a.LastEvent == event {
			return true, nil
		}
	}
	return false, nil
}

func (r *memRepo) Resolved(_ context.Context, key string) (time.Time, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.resolved[key]
	return at, ok, nil
}

func (r *memRepo) SetResolved(_ context.Context, key string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved == nil {
		r.resolved = map[string]time.Time{}
	}
	if prev, ok := r.resolved[key]; !ok || at.After(prev) {
		r.resolved[key] = at
	}
	return nil
}

func (r *memRepo) Create(_ context.Context, a domain.Alert) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alerts = append(r.alerts, a)
	return nil
}

func (r *memRepo) Save(_ context.Context, a domain.Alert) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.alerts {
		if r.alerts[i].ID == a.ID {
			r.alerts[i] = a
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *memRepo) Get(_ context.Context, id string) (domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.alerts {
		if a.ID == id {
			return a, nil
		}
	}
	return domain.Alert{}, domain.ErrNotFound
}

func (r *memRepo) List(_ context.Context, q app.ListQuery) ([]domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Alert
	for _, a := range r.alerts {
		if (a.ProjectID == "" && !q.Platform) || (a.ProjectID != "" && !slices.Contains(q.ProjectIDs, a.ProjectID)) {
			continue
		}
		if q.ActiveOnly && !a.Active() {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func (r *memRepo) Preferences(_ context.Context, userID string) (domain.Preferences, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.prefs[userID]; ok {
		return p, nil
	}
	return domain.DefaultPreferences(userID), nil
}

func (r *memRepo) SavePreferences(_ context.Context, p domain.Preferences, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prefs[p.UserID] = p
	return nil
}

type fakeProjects struct {
	visible map[string][]app.ProjectRef // user id → projects
	members map[string][]string
	admins  map[string][]string
}

func (f fakeProjects) Visible(_ context.Context, p auth.Principal) ([]app.ProjectRef, error) {
	return f.visible[p.UserID], nil
}

func (f fakeProjects) Name(_ context.Context, id string) (string, error) {
	if id == "p1" {
		return "Shop", nil
	}
	return "", domain.ErrNotFound
}

func (f fakeProjects) Members(_ context.Context, id string) ([]string, error) {
	return f.members[id], nil
}

func (f fakeProjects) Admins(_ context.Context, id string) ([]string, error) {
	return f.admins[id], nil
}

type fakePeople struct {
	owners []string
	chats  map[string]int64
}

func (f fakePeople) Owners(context.Context) ([]string, error) { return f.owners, nil }

func (f fakePeople) TelegramChat(_ context.Context, u string) (int64, bool, error) {
	c, ok := f.chats[u]
	return c, ok, nil
}

type fakeApprovals map[string]bool

func (f fakeApprovals) Pending(_ context.Context, id string) (bool, error) { return f[id], nil }

type noTx struct{}

func (noTx) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type audit struct {
	mu    sync.Mutex
	kinds []string
}

func (a *audit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil { // as strict as the real log
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.kinds = append(a.kinds, e.Kind)
	return nil
}

type outbox struct {
	mu   sync.Mutex
	msgs []messaging.Message
}

func (o *outbox) Enqueue(_ context.Context, m messaging.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.msgs = append(o.msgs, m)
	return nil
}

func (o *outbox) sent(t *testing.T) []app.SendPayload {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []app.SendPayload
	for _, m := range o.msgs {
		if m.Topic != app.TopicTelegramSend || m.Adapter != app.AdapterTelegram {
			t.Fatalf("unexpected message %+v", m)
		}
		var p app.SendPayload
		if err := json.Unmarshal(m.Payload, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

var (
	owner  = auth.Principal{UserID: "owner", Login: "owner", Owner: true}
	admin  = auth.Principal{UserID: "admin", Login: "admin"}
	member = auth.Principal{UserID: "member", Login: "member"}
	alien  = auth.Principal{UserID: "alien", Login: "alien"}
)

type fixture struct {
	svc     *app.Service
	repo    *memRepo
	out     *outbox
	audit   *audit
	notices *memNotices
	clock   *clock
}

func newFixture() fixture {
	repo := &memRepo{prefs: map[string]domain.Preferences{}}
	out, au := &outbox{}, &audit{}
	ns, clk := &memNotices{}, &clock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	n := 0
	var mu sync.Mutex
	svc := &app.Service{
		Repo: repo,
		Projects: fakeProjects{
			visible: map[string][]app.ProjectRef{
				"owner":  {{ID: "p1", Name: "Shop", Role: "owner"}, {ID: "p2", Name: "Other", Role: "owner"}},
				"admin":  {{ID: "p1", Name: "Shop", Role: app.RoleProjectAdmin}},
				"member": {{ID: "p1", Name: "Shop", Role: "member"}},
				"alien":  {{ID: "p2", Name: "Other", Role: app.RoleProjectAdmin}},
			},
			members: map[string][]string{"p1": {"admin", "member"}},
			admins:  map[string][]string{"p1": {"admin"}},
		},
		People:    fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100, "member": 300}},
		Approvals: fakeApprovals{"AP1": true, "AP2": true, "AP3": true},
		Tx:        noTx{}, Audit: au, Outbox: out, Notices: ns,
		Now: clk.now,
		NewID: func() string {
			mu.Lock()
			defer mu.Unlock()
			n++
			return "A" + strconv.Itoa(n)
		},
	}
	return fixture{svc: svc, repo: repo, out: out, audit: au, notices: ns, clock: clk}
}

func runnerDown(sev domain.Severity) domain.Occurrence {
	return domain.Occurrence{Kind: domain.KindRunnerUnreachable, Severity: sev, DedupKey: "runner/r1/unreachable", Subject: "r1"}
}

// AC: dedup — repeats group into the active alert; a redelivered event is not counted twice; only new and
// escalated alerts notify; linked Owners get a Telegram message with a Mini App deep link.
func TestRaiseGroupsAndNotifies(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	for _, ev := range []string{"e1", "e1", "e2"} {
		if err := f.svc.Raise(ctx, ev, runnerDown(domain.SeverityWarning)); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.repo.alerts) != 1 || f.repo.alerts[0].Occurrences != 2 {
		t.Fatalf("alerts = %+v", f.repo.alerts)
	}
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 100 || sent[0].StartParam != "alert_A1" || !strings.Contains(sent[0].Text, "r1") {
		t.Fatalf("sent = %+v", sent)
	}
	if err := f.svc.Raise(ctx, "e3", runnerDown(domain.SeverityCritical)); err != nil {
		t.Fatal(err)
	}
	if got := len(f.out.sent(t)); got != 2 {
		t.Fatalf("escalation sent %d messages in total, want 2", got)
	}
	// A system resolve closes it; the next occurrence is a new alert.
	if err := f.svc.ResolveKey(ctx, "runner/r1/unreachable"); err != nil {
		t.Fatal(err)
	}
	// Review: a redelivery of the last event after the alert closed does not open a duplicate.
	if err := f.svc.Raise(ctx, "e3", runnerDown(domain.SeverityCritical)); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.alerts) != 1 {
		t.Fatalf("redelivery after close opened a duplicate: %+v", f.repo.alerts)
	}
	if err := f.svc.Raise(ctx, "e4", runnerDown(domain.SeverityWarning)); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.alerts) != 2 || f.repo.alerts[0].State != domain.StateResolved {
		t.Fatalf("alerts = %+v", f.repo.alerts)
	}
}

// AC: project isolation — platform alerts are the Owner's; project alerts are visible to the project's members,
// managed by its admins; others get not-found.
func TestVisibilityAndActions(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if err := f.svc.Raise(ctx, "e1", runnerDown(domain.SeverityWarning)); err != nil {
		t.Fatal(err)
	}
	proj := domain.Occurrence{ProjectID: "p1", Kind: "ci_failed", Severity: domain.SeverityWarning, DedupKey: "ci/p1/dev", Subject: "dev"}
	if err := f.svc.Raise(ctx, "e2", proj); err != nil {
		t.Fatal(err)
	}
	count := func(p auth.Principal) int {
		vs, err := f.svc.List(ctx, p, false)
		if err != nil {
			t.Fatal(err)
		}
		return len(vs)
	}
	if count(owner) != 2 || count(admin) != 1 || count(member) != 1 || count(alien) != 0 {
		t.Fatalf("visible: owner %d admin %d member %d alien %d", count(owner), count(admin), count(member), count(alien))
	}
	if _, err := f.svc.Act(ctx, alien, "A2", app.ActionAcknowledge); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("alien: %v", err)
	}
	if _, err := f.svc.Act(ctx, admin, "A1", app.ActionAcknowledge); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("admin on platform alert: %v", err)
	}
	if _, err := f.svc.Act(ctx, member, "A2", app.ActionDismiss); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	v, err := f.svc.Act(ctx, admin, "A2", app.ActionAcknowledge)
	if err != nil || v.Alert.State != domain.StateAcknowledged || v.Alert.AckedBy != "admin" {
		t.Fatalf("admin ack: %+v %v", v, err)
	}
	if _, err := f.svc.Act(ctx, owner, "A2", app.ActionAcknowledge); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("double ack: %v", err)
	}
	if _, err := f.svc.Act(ctx, owner, "A2", app.ActionResolve); err != nil {
		t.Fatal(err)
	}
	if vs, _ := f.svc.List(ctx, owner, true); len(vs) != 1 {
		t.Fatalf("active = %d, want 1", len(vs))
	}
	if !slices.Equal(f.audit.kinds, []string{app.KindAcknowledged, app.KindResolved}) {
		t.Fatalf("audit = %q", f.audit.kinds)
	}
	// The project alert notified the linked Owner and the linked member (not the unlinked admin).
	var chats []int64
	for _, s := range f.out.sent(t) {
		if s.StartParam == "alert_A2" {
			chats = append(chats, s.ChatID)
		}
	}
	if slices.Sort(chats); !slices.Equal(chats, []int64{100, 300}) {
		t.Fatalf("chats = %v", chats)
	}
}

// KIN-106: a pending merge into dev (integrate_dev) reads as such, in the Owner's language.
func TestNotifyMergeApproval(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if _, err := f.svc.SavePreferences(ctx, owner, "ru", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.NotifyApproval(ctx, app.ApprovalRequest{ApprovalID: "AP3", ProjectID: "p1", TaskID: "T1", Risk: "L2",
		Reason: "plan", Scope: "integrate_dev"}); err != nil {
		t.Fatal(err)
	}
	if s := f.out.sent(t); len(s) != 1 || !strings.Contains(s[0].Text, "слияние в dev") || s[0].StartParam != "approval_AP3" {
		t.Fatalf("merge approval sent = %+v", s)
	}
}

// AC: approval notification only to linked Owners who want it, in their language, opening the approval in the
// Mini App (no decision from the chat); per-type opt-out.
func TestNotifyApprovalHonoursPreferences(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if _, err := f.svc.SavePreferences(ctx, owner, "ru", nil, nil); err != nil {
		t.Fatal(err)
	}
	req := app.ApprovalRequest{ApprovalID: "AP1", ProjectID: "p1", TaskID: "T1", Risk: "L2", Reason: "execute"}
	if err := f.svc.NotifyApproval(ctx, req); err != nil {
		t.Fatal(err)
	}
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 100 || sent[0].StartParam != "approval_AP1" ||
		!strings.Contains(sent[0].Text, "Shop") || !strings.Contains(sent[0].Text, "одобрение") || sent[0].Button == "" {
		t.Fatalf("sent = %+v", sent)
	}
	if f.out.msgs[0].Key != "approval/AP1/owner" {
		t.Fatalf("key = %q", f.out.msgs[0].Key)
	}
	v, err := f.svc.SavePreferences(ctx, owner, "en", []domain.NotificationType{domain.NotifyApprovalRequested}, nil)
	if err != nil || !v.TelegramLinked || v.Preferences.Wants(domain.NotifyApprovalRequested) {
		t.Fatalf("prefs = %+v, %v", v, err)
	}
	if err := f.svc.NotifyApproval(ctx, app.ApprovalRequest{ApprovalID: "AP2"}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.out.sent(t)); got != 1 {
		t.Fatalf("opted-out owner still notified (%d messages)", got)
	}
	// Review: an approval decided meanwhile is not announced.
	if _, err := f.svc.SavePreferences(ctx, owner, "en", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.NotifyApproval(ctx, app.ApprovalRequest{ApprovalID: "DECIDED"}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.out.sent(t)); got != 1 {
		t.Fatalf("decided approval announced (%d messages)", got)
	}
	var ve *domain.ValidationError
	if _, err := f.svc.SavePreferences(ctx, owner, "xx", nil, nil); !errors.As(err, &ve) {
		t.Fatalf("invalid language: %v", err)
	}
}

// KIN-62 AC: a finished task notifies the Owners, the project's admins and the task's author (while still a
// member), each linked user who wants task_finished once, in their language, with a Mini App link to the task.
func TestNotifyTaskReachesItsAudienceOnce(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.People = fakePeople{owners: []string{"owner"},
		chats: map[string]int64{"owner": 100, "admin": 200, "member": 300, "alien": 400, "gone": 500}}
	if _, err := f.svc.SavePreferences(ctx, member, "ru", nil, nil); err != nil {
		t.Fatal(err)
	}
	ev := app.TaskFinished{TaskID: "T1", ProjectID: "p1", State: app.TaskFailed, Title: "Fix login", CreatedBy: "member"}
	if err := f.svc.NotifyTask(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.NotifyTask(ctx, ev); err != nil { // a redelivery adds nothing
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	chats := map[int64]app.SendPayload{}
	for _, p := range sent {
		chats[p.ChatID] = p
	}
	if len(sent) != 3 || len(chats) != 3 || chats[100].Text == "" || chats[200].Text == "" {
		t.Fatalf("sent = %+v", sent)
	}
	ru := chats[300]
	if ru.StartParam != "work_T1" || ru.Button != "Открыть задачу" || !strings.Contains(ru.Text, "Не получилось") ||
		!strings.Contains(ru.Text, "Shop") || !strings.Contains(ru.Text, "Fix login") {
		t.Fatalf("member message = %+v", ru)
	}
	keys := []string{}
	for _, m := range f.out.msgs {
		keys = append(keys, m.Key)
	}
	slices.Sort(keys)
	if want := []string{"tasknotice/admin/1", "tasknotice/member/2", "tasknotice/owner/3"}; !slices.Equal(keys, want) {
		t.Fatalf("keys = %v", keys)
	}

	// An author who left the project (or a stranger named as author) learns nothing about it.
	f.out.msgs = nil
	if err := f.svc.NotifyTask(ctx, app.TaskFinished{TaskID: "T2", ProjectID: "p1", State: app.TaskCompleted,
		Title: "x", CreatedBy: "gone"}); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	for _, p := range f.out.sent(t) {
		if p.ChatID == 500 || p.ChatID == 400 {
			t.Fatalf("non-member notified: %+v", p)
		}
	}
	if got := len(f.out.msgs); got != 2 {
		t.Fatalf("messages = %d, want owner + admin", got)
	}
}

func TestNotifyTaskHonoursPreferencesAndValidates(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if _, err := f.svc.SavePreferences(ctx, owner, "en", []domain.NotificationType{domain.NotifyTaskFinished}, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.NotifyTask(ctx, app.TaskFinished{TaskID: "T1", ProjectID: "p1", State: app.TaskCompleted,
		Title: "x", CreatedBy: "member"}); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 300 || !strings.Contains(sent[0].Text, "completed") {
		t.Fatalf("sent = %+v (owner opted out; admin has no Telegram)", sent)
	}
	var ve *domain.ValidationError
	for _, bad := range []app.TaskFinished{{ProjectID: "p1", State: app.TaskFailed, TaskID: ""}, {TaskID: "T1", State: app.TaskFailed},
		{TaskID: "T1", ProjectID: "p1", State: "CANCELLED"}} {
		if err := f.svc.NotifyTask(ctx, bad); !errors.As(err, &ve) {
			t.Fatalf("%+v: err = %v", bad, err)
		}
	}
}

// KIN-88: an occurrence that asks to notify again (a CLI hold parked) is sent though the alert is already critical.
func TestRaiseNotifiesAgainWhenAsked(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	if err := f.svc.Raise(ctx, "e1", runnerDown(domain.SeverityCritical)); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Raise(ctx, "e2", runnerDown(domain.SeverityCritical)); err != nil {
		t.Fatal(err)
	}
	parked := runnerDown(domain.SeverityCritical)
	parked.Notify = true
	if err := f.svc.Raise(ctx, "e3", parked); err != nil {
		t.Fatal(err)
	}
	if got := len(f.out.sent(t)); got != 2 {
		t.Fatalf("sent %d messages, want 2 (the new alert and the parked hold)", got)
	}
}

// KIN-99: a timed occurrence observed no later than the last "anomaly ended" event of its key is over: it opens no
// alert and, when an untimed occurrence opened one since, is not grouped into it either. A stale "ended" event (the
// alert is newer) resolves nothing and leaves no time behind.
func TestRaiseIgnoresOccurrencesTheLastResolveEnded(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	t0 := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	at := func(o domain.Occurrence, when time.Time) domain.Occurrence { o.ObservedAt = when; return o }
	key := runnerDown(domain.SeverityWarning).DedupKey

	if err := f.svc.ResolveKeyObservedAt(ctx, key, t0); err != nil { // nothing active yet
		t.Fatal(err)
	}
	if err := f.svc.Raise(ctx, "e1", at(runnerDown(domain.SeverityWarning), t0)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.Active(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an occurrence the resolve ended opened an alert: %v", err)
	}
	if err := f.svc.Raise(ctx, "e2", runnerDown(domain.SeverityWarning)); err != nil { // untimed: opens as before
		t.Fatal(err)
	}
	if err := f.svc.Raise(ctx, "e3", at(runnerDown(domain.SeverityCritical), t0.Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	a, err := f.repo.Active(ctx, key)
	if err != nil || a.Occurrences != 1 || a.Severity != domain.SeverityWarning {
		t.Fatalf("an ended occurrence was grouped: %+v, %v", a, err)
	}
	if err := f.svc.Raise(ctx, "e4", at(runnerDown(domain.SeverityWarning), t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ResolveKeyObservedAt(ctx, key, t0.Add(time.Hour)); err != nil { // older than the alert: stale
		t.Fatal(err)
	}
	if _, err := f.repo.Active(ctx, key); err != nil {
		t.Fatalf("a stale resolve closed the alert: %v", err)
	}
	if got, _, _ := f.repo.Resolved(ctx, key); !got.Equal(t0) {
		t.Fatalf("a stale resolve moved the tombstone to %v", got)
	}
}

// KIN-142: a used-up CLI window notifies the Owner on Telegram through the alert notifications.
func TestCLIUsageLimitHitNotifiesTheOwner(t *testing.T) {
	t.Parallel()
	f := newFixture()
	o := domain.Occurrence{Kind: domain.KindCLIUsageLimitHit, Severity: domain.SeverityWarning,
		DedupKey: "cli-usage/r1/claude/five_hour/1", Subject: "claude @ r1", Details: map[string]string{"runnerId": "r1",
			"cli": "claude", "window": "five_hour", "resetsAt": "2026-12-07T17:00:00Z", "usedPercent": "100"}}
	if err := f.svc.Raise(t.Context(), "e1", o); err != nil {
		t.Fatal(err)
	}
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 100 || !strings.Contains(sent[0].Text, "claude on machine r1 has used up its five_hour limit window") {
		t.Fatalf("sent = %+v", sent)
	}
}

type fakeNames struct {
	runners, tasks map[string]string
	calls          *int
}

func (f fakeNames) RunnerNames(_ context.Context, ids []string) (map[string]string, error) {
	*f.calls++
	return pick(f.runners, ids), nil
}

func (f fakeNames) TaskTitles(_ context.Context, ids []string) (map[string]string, error) {
	*f.calls++
	return pick(f.tasks, ids), nil
}

func pick(m map[string]string, ids []string) map[string]string {
	out := map[string]string{}
	for _, id := range ids {
		if v, ok := m[id]; ok {
			out[id] = v
		}
	}
	return out
}

// AC (KIN-179): the list names the runners and tasks its alerts refer to (one lookup each per list), so the UI shows
// "build-01" and the task's title instead of raw IDs; unknown IDs stay unnamed, and no names port names nothing.
func TestListNamesRunnersAndTasks(t *testing.T) {
	t.Parallel()
	f := newFixture()
	calls := 0
	f.svc.Names = fakeNames{runners: map[string]string{"R1": "build-01", "R2": "anna-macbook"},
		tasks: map[string]string{"T1": "Fix login"}, calls: &calls}
	ctx := t.Context()
	occs := []domain.Occurrence{
		{Kind: domain.KindRunnerUnreachable, Severity: domain.SeverityWarning, DedupKey: "runner/R1", Subject: "R1"},
		{Kind: domain.KindStorageLevel, Severity: domain.SeverityWarning, DedupKey: "disk/R2", Subject: "R2/workspaces",
			Details: map[string]string{"machineId": "R2", "role": "workspaces"}},
		{ProjectID: "p1", Kind: domain.KindTaskBlocked, Severity: domain.SeverityWarning, DedupKey: "task/T1", Subject: "T1"},
		{Kind: domain.KindRunnerUnreachable, Severity: domain.SeverityWarning, DedupKey: "runner/R9", Subject: "R9"},
	}
	for i, o := range occs {
		if err := f.svc.Raise(ctx, "e"+strconv.Itoa(i), o); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := f.svc.List(ctx, owner, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]string{}
	for _, v := range vs {
		got[v.Alert.Subject] = v.Names
	}
	want := map[string]map[string]string{
		"R1": {"R1": "build-01"}, "R2/workspaces": {"R2": "anna-macbook"}, "T1": {"T1": "Fix login"}, "R9": {},
	}
	for s, w := range want {
		if !maps.Equal(got[s], w) {
			t.Errorf("names of %s = %v, want %v", s, got[s], w)
		}
	}
	if calls != 2 {
		t.Errorf("lookups = %d, want one for runners and one for tasks", calls)
	}

	// A project member sees the task's title, never a runner's name, even on a project alert that refers to a runner.
	if err := f.svc.Raise(ctx, "e9", domain.Occurrence{ProjectID: "p1", Kind: domain.KindCLIHeld, Severity: domain.SeverityWarning,
		DedupKey: "cli/R1", Subject: "claude @ R1", Details: map[string]string{"runnerId": "R1"}}); err != nil {
		t.Fatal(err)
	}
	ms, err := f.svc.List(ctx, member, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range ms {
		if _, named := v.Names["R1"]; named || (v.Alert.Subject == "T1" && v.Names["T1"] != "Fix login") {
			t.Errorf("member's names of %s = %v", v.Alert.Subject, v.Names)
		}
	}

	f.svc.Names = nil
	if vs, err := f.svc.List(ctx, owner, true); err != nil || len(vs) != 5 || len(vs[0].Names) != 0 {
		t.Fatalf("without a names port: %d views, err %v", len(vs), err)
	}
}

// recordingNames records which ids each lookup was asked for.
type recordingNames struct{ runners, tasks *[]string }

func (n recordingNames) RunnerNames(_ context.Context, ids []string) (map[string]string, error) {
	*n.runners = append(*n.runners, ids...)
	return map[string]string{"R1": "build-01"}, nil
}

func (n recordingNames) TaskTitles(_ context.Context, ids []string) (map[string]string, error) {
	*n.tasks = append(*n.tasks, ids...)
	return map[string]string{"T1": "Fix login"}, nil
}

// AC (KIN-181): runner names stay the Owner's — a project member's list never even asks for them (not just hides the
// answer), while the Owner's list asks once for every distinct runner and task id of the whole list.
func TestRunnerNamesAreLookedUpOnlyForTheOwner(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	for i, o := range []domain.Occurrence{
		{ProjectID: "p1", Kind: domain.KindCLIHeld, Severity: domain.SeverityWarning, DedupKey: "cli/R1",
			Subject: "claude @ R1", Details: map[string]string{"runnerId": "R1"}},
		{ProjectID: "p1", Kind: domain.KindTaskBlocked, Severity: domain.SeverityWarning, DedupKey: "task/T1", Subject: "T1"},
		{Kind: domain.KindRunnerUnreachable, Severity: domain.SeverityWarning, DedupKey: "runner/R1", Subject: "R1"},
	} {
		if err := f.svc.Raise(ctx, "e"+strconv.Itoa(i), o); err != nil {
			t.Fatal(err)
		}
	}

	var runnerIDs, taskIDs []string
	f.svc.Names = recordingNames{runners: &runnerIDs, tasks: &taskIDs}
	if _, err := f.svc.List(ctx, member, true); err != nil {
		t.Fatal(err)
	}
	if len(runnerIDs) != 0 || !slices.Equal(taskIDs, []string{"T1"}) {
		t.Fatalf("member's lookups: runners %v, tasks %v; want none and [T1]", runnerIDs, taskIDs)
	}

	runnerIDs, taskIDs = nil, nil
	vs, err := f.svc.List(ctx, owner, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(runnerIDs, []string{"R1"}) || !slices.Equal(taskIDs, []string{"T1"}) {
		t.Fatalf("owner's lookups: runners %v, tasks %v; want [R1] and [T1]", runnerIDs, taskIDs)
	}
	for _, v := range vs {
		if v.Alert.Subject == "R1" && v.Names["R1"] != "build-01" {
			t.Errorf("owner's names of R1 = %v", v.Names)
		}
	}
}
