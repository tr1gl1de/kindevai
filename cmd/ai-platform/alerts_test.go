package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	alertshttp "github.com/tr1gl1de/kindevai/internal/alerts/adapters/httpapi"
	alertsdb "github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	alertsdomain "github.com/tr1gl1de/kindevai/internal/alerts/domain"
	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflownotify "github.com/tr1gl1de/kindevai/internal/workflow/adapters/notify"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func workflowTask(id, project, title, author, state string) workflow.Task {
	return workflow.Task{ID: id, ProjectID: project, Title: title, CreatedBy: author, State: workflow.TaskState(state)}
}

// fakeBotAPI records sendMessage calls; no real Telegram call is made.
type fakeBotAPI struct {
	mu     sync.Mutex
	paths  []string
	bodies []string
}

func (f *fakeBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.bodies = append(f.bodies, string(b))
	f.mu.Unlock()
	_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
}

// AC (KIN-40): events emitted before the Alert Center existed (dead for lack of a handler) are redelivered once
// it is wired; they become alerts and Telegram messages to the linked Owner with Mini App deep links.
func TestAlertCenterDrainsDeadEventsIntoAlertsAndTelegram(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', '2026-11-25T10:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', '2026-11-25T10:00:00Z')",
		`INSERT INTO tasks(id, project_id, title, state, plan_revision, created_at, updated_at, version)
		 VALUES ('T1', 'p1', 'Billing', 'AWAITING_APPROVAL', 1, 'x', 'x', 1)`,
		"INSERT INTO task_plan_revisions(task_id, revision, plan_json, plan_hash, risk, created_at) VALUES ('T1', 1, '{}', '1111111111111111111111111111111111111111111111111111111111111111', 'L2', 'x')",
		`INSERT INTO approvals(id, project_id, task_id, task_title, plan_revision, plan_hash, scope, reason, risk, state, requested_at)
		 VALUES ('AP1', 'p1', 'T1', 'Billing', 1, '1111111111111111111111111111111111111111111111111111111111111111', 'execute', 'plan', 'L2', 'pending', '2026-11-25T10:00:00Z')`,
	} {
		if _, err := inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tg := identitydb.NewTelegramRepository(inst.DB)
	if err := tg.CreateIdentity(ctx, identity.TelegramIdentity{UserID: "u1", TelegramID: 4242, LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := tg.SaveSettings(ctx, identity.BotSettings{BotUsername: "kin_bot", AppShortName: "app"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	vault := botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}}
	if err := vault.SetBotToken(ctx, "123456:AAH-test-token", "u1"); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.DiscardHandler)
	msg := newMessaging(inst, logger)
	for _, m := range []messaging.Message{
		{Adapter: runnersapp.AdapterAlerts, Topic: runnersapp.TopicRunnerUnreachable, Key: "runner/r1/unreachable/1",
			Payload: []byte(`{"runnerId":"r1","since":"2026-11-25T10:00:00Z","missedHeartbeats":3}`)},
		{Adapter: approvalsapp.AdapterTelegram, Topic: approvalsapp.TopicApprovalRequested, Key: "approval/AP1/requested",
			Payload: []byte(`{"approvalId":"AP1","projectId":"p1","taskId":"T1","planRevision":1,"scope":"execute","reason":"plan","risk":"L2"}`)},
	} {
		if err := msg.Outbox.Enqueue(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := msg.Outbox.Poll(ctx); err != nil { // no handlers yet: both go dead
		t.Fatal(err)
	}
	if dead, _ := msg.Outbox.Dead(ctx, 10); len(dead) != 2 {
		t.Fatalf("dead before wiring = %d", len(dead))
	}

	api := &fakeBotAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	newAlerts(inst, msg, newAudit(inst, logger), identitydb.NewUserRepository(inst.DB), srv.URL, logger)
	if n, err := msg.Outbox.RetryUnhandled(ctx); err != nil || n != 2 {
		t.Fatalf("requeued %d, %v", n, err)
	}
	for range 10 {
		if n, err := msg.Outbox.Poll(ctx); err != nil {
			t.Fatal(err)
		} else if n == 0 {
			break
		}
	}
	if dead, _ := msg.Outbox.Dead(ctx, 10); len(dead) != 0 {
		t.Fatalf("still dead: %+v", dead)
	}
	a, err := alertsdb.New(inst.DB).Active(ctx, "runner/r1/unreachable")
	if err != nil || a.Kind != alertsdomain.KindRunnerUnreachable || a.ProjectID != "" {
		t.Fatalf("alert = %+v, %v", a, err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.bodies) != 2 {
		t.Fatalf("telegram calls = %d", len(api.bodies))
	}
	all := strings.Join(api.bodies, "\n")
	for _, want := range []string{`"chat_id":4242`, "startapp=approval_AP1", "startapp=alert_" + a.ID, "https://t.me/kin_bot/app"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in %s", want, all)
		}
	}
	for _, b := range api.bodies {
		var m map[string]any
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b, "AAH-test-token") {
			t.Fatal("token in a message body")
		}
	}
}

// telegramEnv is the Alert Center on a fake Bot API: project p1 (Alpha) with the Owner u1, the admin u2 and the members
// u3 and u4, all with Telegram linked (chats 100…103).
type telegramEnv struct {
	inst *bootstrap.Installation
	msg  *messagingModule
	api  *fakeBotAPI
	mod  server.Module
	svc  *alertsapp.Service
	mu   sync.Mutex
	at   time.Time
}

func newTelegramEnv(t *testing.T) *telegramEnv {
	t.Helper()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', '2026-11-25T10:00:00Z')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u2', 'admin', 'h', 'user', '2026-11-25T10:00:00Z')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u3', 'author', 'h', 'user', '2026-11-25T10:00:00Z')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u4', 'other', 'h', 'user', '2026-11-25T10:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', '2026-11-25T10:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'u2', 'project_admin', '2026-11-25T10:00:00Z'), ('p1', 'u3', 'member', '2026-11-25T10:00:00Z'), ('p1', 'u4', 'member', '2026-11-25T10:00:00Z')",
	} {
		if _, err := inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tg := identitydb.NewTelegramRepository(inst.DB)
	for i, u := range []string{"u1", "u2", "u3", "u4"} {
		if err := tg.CreateIdentity(ctx, identity.TelegramIdentity{UserID: u, TelegramID: int64(100 + i), LinkedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tg.SaveSettings(ctx, identity.BotSettings{BotUsername: "kin_bot", AppShortName: "app"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	vault := botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}}
	if err := vault.SetBotToken(ctx, "123456:AAH-test-token", "u1"); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	msg := newMessaging(inst, logger)
	api := &fakeBotAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	alerts := newAlerts(inst, msg, newAudit(inst, logger), identitydb.NewUserRepository(inst.DB), srv.URL, logger)
	alertsPublicURL(alerts, "https://ai.example.com/,http://lan")
	svc := alerts.(*alertshttp.Handler).Service
	e := &telegramEnv{inst: inst, msg: msg, api: api, mod: alerts, svc: svc, at: time.Now()}
	svc.Now = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.at }
	return e
}

// drain delivers the outbox until it is empty; nothing may be dead.
func (e *telegramEnv) drain(t *testing.T) {
	t.Helper()
	for range 10 {
		if n, err := e.msg.Outbox.Poll(t.Context()); err != nil {
			t.Fatal(err)
		} else if n == 0 {
			break
		}
	}
	if dead, _ := e.msg.Outbox.Dead(t.Context(), 10); len(dead) != 0 {
		t.Fatalf("dead: %+v", dead)
	}
}

// flush delivers the outbox, ends the notices' window and returns how many messages went out.
func (e *telegramEnv) flush(t *testing.T) int {
	t.Helper()
	e.drain(t)
	e.mu.Lock()
	e.at = e.at.Add(time.Minute)
	e.mu.Unlock()
	n, err := e.svc.FlushTaskNotices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e.drain(t)
	return n
}

// sent returns the Bot API request bodies so far.
func (e *telegramEnv) sent() []string {
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	return slices.Clone(e.api.bodies)
}

// KIN-62/KIN-144 AC: the workflow enqueues telegram.task_event in the task's transaction; the Alert Center groups a
// task's events for a minute and turns them into one Telegram message to the Owner, the project's admin and the
// task's author (a plain member), each once, with a Mini App link and a browser link to the task; a member who is
// not the author is not told; an event enqueued in a rolled-back transaction sends nothing.
func TestTaskFinishedReachesTheAudienceInTelegram(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := newTelegramEnv(t)
	inst, msg := e.inst, e.msg

	task := workflowTask("T1", "p1", "Fix login", "u3", "FAILED")
	n := workflownotify.Notifier{Outbox: msg.Outbox}
	tx := db.Transactor{DB: inst.DB}
	boom := errors.New("rolled back")
	if err := tx.InTx(ctx, func(ctx context.Context) error {
		if err := n.TaskEvent(ctx, task, workflowapp.TaskEvent{Kind: workflowapp.EventBlocked, Seq: "v1", Reason: "runner"}); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	pr := workflowapp.TaskEvent{Kind: workflowapp.EventPROpened, Seq: "pr7", PullRequest: 7}
	failed := workflowapp.TaskEvent{Kind: workflowapp.EventFailed, Seq: "v3"}
	for _, ev := range []workflowapp.TaskEvent{pr, failed, failed} { // a repeated event is one notice per user
		if err := n.TaskEvent(ctx, task, ev); err != nil {
			t.Fatal(err)
		}
	}
	if sent := e.flush(t); sent != 3 {
		t.Fatalf("flush = %d", sent)
	}
	bodies := e.sent()
	all := strings.Join(bodies, "\n")
	if len(bodies) != 3 || strings.Contains(all, `"chat_id":103`) {
		t.Fatalf("telegram calls = %d: %s", len(bodies), all)
	}
	for _, want := range []string{`"chat_id":100`, `"chat_id":101`, `"chat_id":102`, "startapp=task_T1", "Fix login", "Alpha",
		"#7", "Task failed", "https://ai.example.com/tasks/T1"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in %s", want, all)
		}
	}
	if strings.Contains(all, "Blocked") {
		t.Fatalf("a rolled-back event was sent: %s", all)
	}
}

// KIN-62: the served workflow announces finished tasks through the outbox.
func TestServedWorkflowHasTheTaskNotifier(t *testing.T) {
	t.Parallel()
	inst, err := bootstrap.Run(t.Context(), bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	logger := slog.New(slog.DiscardHandler)
	msg := newMessaging(inst, logger)
	audit := newAudit(inst, logger)
	apv := newApprovals(inst, msg, audit, newIntegrations(inst, msg, audit, "", logger), logger)
	if _, ok := apv.Workflow.Notifier.(workflownotify.Notifier); !ok {
		t.Fatalf("notifier = %T", apv.Workflow.Notifier)
	}
}
