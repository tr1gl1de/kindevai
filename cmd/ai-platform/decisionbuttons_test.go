package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	alertshttp "github.com/tr1gl1de/kindevai/internal/alerts/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// decisionBotAPI is a Bot API stand-in: sendMessage answers message id 77, getUpdates presses option `option` of the
// first message with callback buttons as Telegram user presser, editMessageText is recorded.
type decisionBotAPI struct {
	mu      sync.Mutex
	presser int64
	option  int
	sent    []map[string]any
	edits   []map[string]any
	pressed bool
}

func (f *decisionBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	switch {
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		f.sent = append(f.sent, m)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":77}}`)
	case strings.HasSuffix(r.URL.Path, "/editMessageText"):
		f.edits = append(f.edits, m)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":77}}`)
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		if f.pressed || len(f.sent) == 0 {
			_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
			return
		}
		f.pressed = true
		rows := f.sent[0]["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
		data := rows[f.option].([]any)[0].(map[string]any)["callback_data"].(string)
		res, _ := json.Marshal([]map[string]any{{"update_id": 7, "callback_query": map[string]any{
			"id": "cbq1", "from": map[string]any{"id": f.presser}, "data": data}}})
		_, _ = io.WriteString(w, `{"ok":true,"result":`+string(res)+`}`)
	case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *decisionBotAPI) snapshot() (sent, edits []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.sent...), append([]map[string]any(nil), f.edits...)
}

// drain delivers the outbox until nothing is left.
func drain(t *testing.T, o *messaging.Outbox) {
	t.Helper()
	for range 20 {
		n, err := o.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	t.Fatal("the outbox does not drain")
}

// AC (KIN-498) as served: a waiting decision of an L1 plan reaches the linked Owner in Telegram with its options as
// signed buttons; the Owner's press comes back through getUpdates → inbox, answers the request as the Owner (audited
// with channel telegram) and the message is edited to show the answer. A press by another Telegram account, or by the
// Owner's account once disabled or holding a temporary password, changes nothing.
func TestServedDecisionIsAnsweredFromTelegram(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		presser  int64
		before   string // SQL run after the message went out, before the press
		answered bool
	}{
		{"the linked owner presses", 4242, "", true},
		{"another Telegram account presses", 9999, "", false},
		{"a disabled owner presses", 4242, "UPDATE users SET disabled_at = '2026-12-17T00:00:00Z' WHERE id = 'owner1'", false},
		{"an owner with a temporary password presses", 4242, "UPDATE users SET must_change_password = 1 WHERE id = 'owner1'", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			logger := slog.New(slog.DiscardHandler)
			inst := bootstrapWhenUnlocked(t, ctx, newDataDir(t))
			t.Cleanup(func() { _ = inst.Close() })
			audit := newAudit(inst, logger)
			msg := newMessaging(inst, logger)
			gh, _ := integrations.NewBaseURL(github.DefaultBaseURL)
			integ := newIntegrations(inst, msg, audit, gh, logger)
			apv := newApprovals(inst, msg, audit, integ, logger)
			channel := newRunnerChannel(inst, apv.Workflow, runners.DefaultRetention(), logger)
			pool := &onePool{}
			apv.Workflow.Runners, apv.Workflow.Dispatcher, apv.Workflow.Agents = pool, runnerDispatcher{ch: channel}, reviewRouter{}
			cp := &controlPlane{inst: inst, wf: apv.Workflow, approvals: apv.Approvals, hub: runnersapp.NewHub()}
			runnerID, _ := cp.seed(t, "p1")
			pool.ids = []string{runnerID}

			api := &decisionBotAPI{presser: c.presser, option: 1}
			srv := httptest.NewServer(api)
			t.Cleanup(srv.Close)
			if err := identitydb.NewTelegramRepository(inst.DB).CreateIdentity(ctx, identity.TelegramIdentity{UserID: "owner1",
				TelegramID: 4242, LinkedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			vault := botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}}
			if err := vault.SetBotToken(ctx, "123456:AAH-test-token", "owner1"); err != nil {
				t.Fatal(err)
			}
			alerts := newAlerts(inst, msg, audit, identitydb.NewUserRepository(inst.DB), srv.URL, logger)
			lim := ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10}, time.Now)
			id := &identityModule{Hasher: password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 1}),
				Auth: &httpapi.AuthHandler{IPLimiter: lim, LoginLimiter: lim}}
			stepUp := newStepUp(inst, msg, audit, id, srv.URL, logger)
			if err := wireDecisionButtons(inst, msg, apv.Workflow, alerts, stepUp, logger); err != nil {
				t.Fatal(err)
			}

			// The agent asks on an L1 plan.
			task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a store"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cp.wf.StartAnalysis(ctx, task.ID); err != nil {
				t.Fatal(err)
			}
			plan := workflow.Plan{Risk: workflow.RiskL1, MaxParallel: 1, Summary: "Add it",
				Steps: []workflow.PlanStep{{Key: "api", Title: "Add the store", Repository: "acme/app", Scope: []string{"api/**"}}}}
			if _, err := cp.wf.SubmitPlan(ctx, task.ID, plan, "u1"); err != nil {
				t.Fatal(err)
			}
			if err := cp.wf.Schedule(ctx); err != nil {
				t.Fatal(err)
			}
			a := lastAssign(t, cp, runnerID)
			ex := runnerExecutions{cp.wf}
			if err := ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, time.Now(), a.Adapter); err != nil {
				t.Fatal(err)
			}
			ask := `{"version":1,"kind":"choice","question":"Which store?","options":[{"id":"sqlite","label":"SQLite"},` +
				`{"id":"files","label":"Files"}]}`
			if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Decision: []byte(ask)}); err != nil {
				t.Fatal(err)
			}
			if err := ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, time.Now()); err != nil {
				t.Fatal(err)
			}

			// The notice goes out after its grouping window with the options as buttons.
			drain(t, msg.Outbox)
			svc := alerts.(*alertshttp.Handler).Service
			svc.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
			if n, err := svc.FlushTaskNotices(ctx); err != nil || n != 1 {
				t.Fatalf("flushed %d, %v", n, err)
			}
			drain(t, msg.Outbox)
			sent, _ := api.snapshot()
			if len(sent) != 1 {
				t.Fatalf("sent %v", sent)
			}
			rows := sent[0]["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
			if b := rows[1].([]any)[0].(map[string]any); b["text"] != "Files" || !strings.HasPrefix(b["callback_data"].(string), "dq:") {
				t.Fatalf("keyboard %v", rows)
			}

			if c.before != "" {
				if _, err := inst.DB.ExecContext(ctx, c.before); err != nil {
					t.Fatal(err)
				}
			}
			// The press comes back through the poller and the inbox.
			if err := stepUp.poller.PollOnce(ctx); err != nil {
				t.Fatal(err)
			}
			if n, err := msg.Inbox.Poll(ctx); err != nil || n != 1 {
				t.Fatalf("inbox processed %d, %v", n, err)
			}
			got, err := cp.wf.TaskDecisions(ctx, ownerP, task.ID)
			if err != nil || len(got.Decisions) != 1 {
				t.Fatalf("%+v %v", got, err)
			}
			d := got.Decisions[0]
			drain(t, msg.Outbox)
			_, edits := api.snapshot()
			if !c.answered {
				if d.State != workflow.DecisionOpen || len(edits) != 0 {
					t.Fatalf("decision %s, edits %v", d.State, edits)
				}
				return
			}
			if d.State != workflow.DecisionAnswered || d.Choice != "files" || d.AnsweredBy != "owner1" {
				t.Fatalf("decision %+v", d)
			}
			var channelOf string
			if err := inst.DB.QueryRowContext(ctx, `SELECT json_extract(details, '$.channel') FROM audit_events WHERE kind = ?`,
				workflowapp.KindDecisionAnswered).Scan(&channelOf); err != nil || channelOf != "telegram" {
				t.Fatalf("audited channel %q, %v", channelOf, err)
			}
			if len(edits) != 1 || edits[0]["message_id"] != float64(77) || edits[0]["chat_id"] != float64(4242) ||
				!strings.Contains(edits[0]["text"].(string), "Answered: «Files» — owner, in Telegram") {
				t.Fatalf("edits %v", edits)
			}
			for _, row := range edits[0]["reply_markup"].(map[string]any)["inline_keyboard"].([]any) {
				if row.([]any)[0].(map[string]any)["callback_data"] != nil {
					t.Fatalf("an option survived the edit: %v", edits[0])
				}
			}
		})
	}
}
