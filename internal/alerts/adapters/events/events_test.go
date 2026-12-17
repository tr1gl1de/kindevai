package events_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/adapters/events"
	alertsdb "github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type nobody struct{}

func (nobody) Visible(context.Context, auth.Principal) ([]app.ProjectRef, error) { return nil, nil }
func (nobody) Name(context.Context, string) (string, error)                      { return "", nil }
func (nobody) Members(context.Context, string) ([]string, error)                 { return nil, nil }
func (nobody) Admins(context.Context, string) ([]string, error)                  { return nil, nil }
func (nobody) Owners(context.Context) ([]string, error)                          { return nil, nil }
func (nobody) TelegramChat(context.Context, string) (int64, bool, error)         { return 0, false, nil }
func (nobody) Pending(context.Context, string) (bool, error)                     { return false, nil }
func (nobody) Record(context.Context, auditapp.Entry) error                      { return nil }
func (nobody) Enqueue(context.Context, messaging.Message) error                  { return nil }

type env struct {
	h    events.Handlers
	repo *alertsdb.Repository
	n    int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(t.Context(), "INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')"); err != nil {
		t.Fatal(err)
	}
	e := &env{repo: alertsdb.New(d)}
	ids := 0
	e.h = events.Handlers{Svc: &app.Service{Repo: e.repo, Projects: nobody{}, People: nobody{}, Approvals: nobody{},
		Tx: db.Transactor{DB: d}, Audit: nobody{}, Outbox: nobody{}, Now: time.Now,
		NewID: func() string { ids++; return "a" + string(rune('0'+ids)) }}}
	return e
}

// deliver hands a payload to a handler as a fresh outbox delivery.
func (e *env) deliver(t *testing.T, fn func(context.Context, messaging.Delivery) error, topic string, p any) error {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	e.n++
	return fn(t.Context(), messaging.Delivery{Topic: topic, Key: topic + "/" + string(rune('a'+e.n)), Payload: b})
}

func (e *env) active(t *testing.T, key string) (domain.Alert, bool) {
	t.Helper()
	a, err := e.repo.Active(t.Context(), key)
	if errors.Is(err, domain.ErrNotFound) {
		return a, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return a, true
}

// KIN-60 AC: each source raises its alert (dedup per subject, right scope and kind) and its paired event resolves it.
func TestSourcesRaiseAndResolve(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		raise, resolve   func(events.Handlers) func(context.Context, messaging.Delivery) error
		raiseP, resolveP any
		key, project     string
		kind             domain.Kind
	}{
		{"egress",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.EgressCheckFailed },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.EgressCheckPassed },
			map[string]any{"runnerId": "r1", "testId": "t1", "code": "egress_ip_mismatch"}, map[string]any{"runnerId": "r1"},
			"runner/r1/egress", "", domain.KindEgressCheckFailed},
		{"ci on branch",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CIFailed },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CIPassed },
			map[string]any{"projectId": "p1", "repository": "acme/shop", "branch": "dev", "conclusion": "failure"},
			map[string]any{"projectId": "p1", "repository": "acme/shop", "branch": "dev"},
			"ci/acme/shop/branch/dev", "p1", domain.KindCIFailed},
		{"ci on pr",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CIFailed },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CIPassed },
			map[string]any{"projectId": "p1", "repository": "acme/shop", "branch": "fix", "pullRequest": 7, "conclusion": "timed_out"},
			map[string]any{"projectId": "p1", "repository": "acme/shop", "branch": "fix", "pullRequest": 7},
			"ci/acme/shop/pr/7", "p1", domain.KindCIFailed},
		{"circuit",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CircuitOpen },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.CircuitClosed },
			map[string]any{"adapter": "youtrack", "failures": 5}, map[string]any{"adapter": "youtrack"},
			"integration/youtrack/circuit", "", domain.KindIntegrationCircuitOpen},
		{"blocked task",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.TaskBlocked },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.TaskUnblocked },
			map[string]any{"projectId": "p1", "taskId": "t9", "reason": "runner"}, map[string]any{"taskId": "t9"},
			"task/t9/blocked", "p1", domain.KindTaskBlocked},
		{"youtrack write", // KIN-107: a failed write-back; the task's next published write closes it
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.YouTrackWriteFailed },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error {
				return h.YouTrackWritePublished
			},
			map[string]any{"projectId": "p1", "taskId": "t9", "issue": "KIN-7", "kind": "comment", "code": "unauthorized"},
			map[string]any{"projectId": "p1", "taskId": "t9"},
			"youtrack/task/t9/write", "p1", domain.KindYouTrackWriteFailed},
		{"storage recovered",
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.StorageLevel },
			func(h events.Handlers) func(context.Context, messaging.Delivery) error { return h.StorageRecovered },
			map[string]any{"machineId": "m1", "role": "data", "level": "high", "usedPercent": 88},
			map[string]any{"machineId": "m1", "role": "data"},
			"storage/m1/data", "", domain.KindStorageLevel},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			for range 2 { // a repeat is grouped into the same alert
				if err := e.deliver(t, c.raise(e.h), "raise", c.raiseP); err != nil {
					t.Fatal(err)
				}
			}
			a, ok := e.active(t, c.key)
			if !ok || a.Kind != c.kind || a.ProjectID != c.project || a.Occurrences != 2 {
				t.Fatalf("alert %+v, active %v", a, ok)
			}
			if err := e.deliver(t, c.resolve(e.h), "resolve", c.resolveP); err != nil {
				t.Fatal(err)
			}
			if _, ok := e.active(t, c.key); ok {
				t.Fatal("still active after the source recovered")
			}
			got, err := e.repo.Get(t.Context(), a.ID)
			if err != nil || got.State != domain.StateResolved || got.ClosedBy != "" {
				t.Fatalf("closed alert %+v, %v", got, err)
			}
		})
	}
}

// KIN-149: an Owner recovery raises its own critical alert (one per recovery, never grouped with an earlier one).
func TestOwnerRecoveredRaisesACriticalAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, id := range []string{"r1", "r2"} {
		if err := e.deliver(t, e.h.OwnerRecovered, "alerts.owner_recovered",
			map[string]any{"userId": "u1", "login": "owner", "recoveryId": id, "at": "2026-12-07T12:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"r1", "r2"} {
		a, ok := e.active(t, events.OwnerRecoveredDedupKey(id))
		if !ok || a.Kind != domain.KindOwnerRecovered || a.Severity != domain.SeverityCritical || a.Subject != "owner" {
			t.Fatalf("alert %+v, active %v", a, ok)
		}
	}
	err := e.deliver(t, e.h.OwnerRecovered, "alerts.owner_recovered", map[string]any{"login": "owner"})
	if !messaging.IsPermanent(err) {
		t.Fatalf("incomplete event: %v", err)
	}
}

// KIN-139 AC: an Owner opening a runner terminal raises an info alert per session ("Terminal opened on <runner> by
// <user>"), which the Alert Center sends to the Owners over Telegram.
func TestTerminalOpenedRaisesAnInfoAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := e.deliver(t, e.h.TerminalOpened, "alerts.runner_terminal_opened",
		map[string]any{"runnerId": "r1", "terminalSession": "s1", "userId": "u1", "login": "owner"}); err != nil {
		t.Fatal(err)
	}
	a, ok := e.active(t, events.TerminalOpenedDedupKey("s1"))
	if !ok || a.Kind != domain.KindTerminalOpened || a.Severity != domain.SeverityInfo || a.Subject != "r1" ||
		a.Details["login"] != "owner" {
		t.Fatalf("alert %+v, active %v", a, ok)
	}
	if err := e.deliver(t, e.h.TerminalOpened, "alerts.runner_terminal_opened", map[string]any{"login": "x"}); !messaging.IsPermanent(err) {
		t.Fatalf("incomplete event: %v", err)
	}
}

// KIN-150: a suspected cloned passkey raises a critical alert for the Owners.
func TestPasskeyCloneSuspectedRaisesACriticalAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := e.deliver(t, e.h.PasskeyCloneSuspected, "alerts.passkey_clone_suspected", map[string]any{"userId": "u1",
		"login": "alice", "passkeyId": "p1", "name": "MacBook", "at": "2026-12-07T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	a, ok := e.active(t, events.PasskeyCloneDedupKey("p1"))
	if !ok || a.Kind != domain.KindPasskeyCloneSuspected || a.Severity != domain.SeverityCritical || a.Subject != "alice" ||
		a.Details["name"] != "MacBook" {
		t.Fatalf("alert %+v, active %v", a, ok)
	}
	err := e.deliver(t, e.h.PasskeyCloneSuspected, "alerts.passkey_clone_suspected", map[string]any{"login": "alice"})
	if !messaging.IsPermanent(err) {
		t.Fatalf("incomplete event: %v", err)
	}
}

// Malformed events can never succeed: they are permanent failures, not retried.
func TestSourcesRejectIncompleteEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for name, fn := range map[string]func(context.Context, messaging.Delivery) error{
		"egress": e.h.EgressCheckFailed, "ci": e.h.CIFailed, "circuit": e.h.CircuitOpen, "blocked": e.h.TaskBlocked,
		"egressOK": e.h.EgressCheckPassed, "ciOK": e.h.CIPassed, "circuitOK": e.h.CircuitClosed,
		"unblocked": e.h.TaskUnblocked, "storageOK": e.h.StorageRecovered,
	} {
		if err := e.deliver(t, fn, name, map[string]any{}); !messaging.IsPermanent(err) {
			t.Errorf("%s: err = %v, want permanent", name, err)
		}
	}
}

// KIN-59: a full runner output storage is one grouped Control Plane alert; output stored again resolves it.
func TestRunnerOutputFullGroupsAndResolves(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	repo := alertsdb.New(d)
	n := 0
	svc := &app.Service{Repo: repo, People: nobody{}, Tx: db.Transactor{DB: d},
		Now:   func() time.Time { return time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC) },
		NewID: func() string { n++; return fmt.Sprintf("a%d", n) }}
	h := events.Handlers{Svc: svc}
	full := func(key string) {
		t.Helper()
		if err := h.RunnerOutputFull(t.Context(), messaging.Delivery{Topic: "alerts.runner_output_full", Key: key,
			Payload: []byte(`{"limitBytes":1073741824,"runnerId":"r1","stepId":"s1"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	full("runner-output/full/1")
	full("runner-output/full/2")
	active, err := repo.List(t.Context(), app.ListQuery{ActiveOnly: true, Platform: true, Limit: 10})
	if err != nil || len(active) != 1 {
		t.Fatalf("active alerts %+v %v", active, err)
	}
	a := active[0]
	if a.Kind != domain.KindRunnerOutputFull || a.Severity != domain.SeverityWarning || a.ProjectID != "" ||
		a.Occurrences != 2 || a.Subject != "control-plane" || a.Details["limitBytes"] != "1073741824" {
		t.Fatalf("alert %+v", a)
	}
	if err := h.RunnerOutputFull(t.Context(), messaging.Delivery{Topic: "alerts.runner_output_full", Key: "k",
		Payload: []byte(`{"limitBytes":"x"}`)}); !messaging.IsPermanent(err) {
		t.Fatalf("malformed payload: %v", err)
	}
	// Runner-supplied ids are clipped to what an alert may hold instead of losing the alert.
	long := strings.Repeat("r", 300)
	if err := h.RunnerOutputFull(t.Context(), messaging.Delivery{Topic: "alerts.runner_output_full", Key: "runner-output/full/3",
		Payload: []byte(`{"limitBytes":1073741824,"runnerId":"` + long + `","stepId":"s\u0007x"}`)}); err != nil {
		t.Fatalf("long runner id: %v", err)
	}
	if active, _ := repo.List(t.Context(), app.ListQuery{ActiveOnly: true, Platform: true, Limit: 10}); len(active) != 1 ||
		active[0].Occurrences != 3 || len(active[0].Details["runnerId"]) > 128 || active[0].Details["stepId"] != "sx" {
		t.Fatalf("clipped alert %+v", active)
	}
	if err := h.RunnerOutputRecovered(t.Context(), messaging.Delivery{Topic: "alerts.runner_output_recovered", Key: "r",
		Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if active, _ := repo.List(t.Context(), app.ListQuery{ActiveOnly: true, Platform: true, Limit: 10}); len(active) != 0 {
		t.Fatalf("still active %+v", active)
	}
}

// KIN-62: a task_finished event that can never succeed (malformed or for a state that is not announced) is a
// permanent failure, not a retry loop.
func TestTaskFinishedRejectsBadEventsPermanently(t *testing.T) {
	t.Parallel()
	h := events.Handlers{Svc: &app.Service{}}
	for _, payload := range []string{`{`, `{"taskId":"t1","projectId":"p1","state":"CANCELLED"}`, `{"projectId":"p1","state":"FAILED"}`} {
		err := h.TaskFinished(t.Context(), messaging.Delivery{Topic: "telegram.task_finished", Payload: []byte(payload)})
		if !messaging.IsPermanent(err) {
			t.Fatalf("%s: err = %v, want permanent", payload, err)
		}
	}
}

// KIN-144: a task event that can never succeed is permanent; a valid one is accepted.
func TestTaskEventRejectsBadEventsPermanently(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.h.Svc.Notices = e.repo
	for _, payload := range []string{`{`, `{"taskId":"t1","projectId":"p1","event":{"kind":"nope"}}`,
		`{"projectId":"p1","event":{"kind":"merged"}}`} {
		err := e.h.TaskEvent(t.Context(), messaging.Delivery{Topic: "telegram.task_event", Key: "k", Payload: []byte(payload)})
		if !messaging.IsPermanent(err) {
			t.Fatalf("%s: err = %v, want permanent", payload, err)
		}
	}
	ok := map[string]any{"taskId": "t1", "projectId": "p1", "title": "x", "event": map[string]any{"kind": "pr_opened", "pullRequest": 3}}
	if err := e.deliver(t, e.h.TaskEvent, "telegram.task_event", ok); err != nil {
		t.Fatal(err)
	}
}

// KIN-83: a held CLI is one platform alert per runner and CLI; it escalates to critical with the streak and resolves
// once the CLI works again (or the Owner marks it ready).
func TestCLIHeldEscalatesAndResolves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	held := func(strikes int, escalated bool) {
		t.Helper()
		if err := e.deliver(t, e.h.CLIHeld, "alerts.cli_held", map[string]any{"runnerId": "r1", "agent": "claude",
			"cause": "auth", "strikes": strikes, "escalated": escalated}); err != nil {
			t.Fatal(err)
		}
	}
	held(1, false)
	a, ok := e.active(t, events.CLIDedupKey("r1", "claude"))
	if !ok || a.Kind != domain.KindCLIHeld || a.Severity != domain.SeverityWarning || a.ProjectID != "" ||
		a.Details["runnerId"] != "r1" || a.Details["agent"] != "claude" || a.Details["cause"] != "auth" {
		t.Fatalf("alert %+v %v", a, ok)
	}
	held(2, false)
	held(3, true)
	if a, _ = e.active(t, events.CLIDedupKey("r1", "claude")); a.Severity != domain.SeverityCritical || a.Occurrences != 3 ||
		a.Details["strikes"] != "3" {
		t.Fatalf("escalated alert %+v", a)
	}
	if err := e.deliver(t, e.h.CLIReady, "alerts.cli_ready", map[string]any{"runnerId": "r1", "agent": "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.active(t, events.CLIDedupKey("r1", "claude")); ok {
		t.Fatal("still active after the CLI is ready")
	}
	for _, fn := range []func(context.Context, messaging.Delivery) error{e.h.CLIHeld, e.h.CLIReady} {
		if err := e.deliver(t, fn, "x", map[string]any{"runnerId": "r1"}); !messaging.IsPermanent(err) {
			t.Fatalf("incomplete event: %v", err)
		}
	}
}

// KIN-88: outbox deliveries of different keys may reorder. A cli_ready observed before the alert's last cli_held
// (event times in the payloads) does not resolve it; a later one does. Parking the hold (already critical) notifies
// again: an acknowledged alert opens again.
func TestCLIReadyOlderThanTheLastHoldKeepsTheAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	key := events.CLIDedupKey("r1", "claude")
	held := func(strikes int, parked bool, at time.Time) {
		t.Helper()
		if err := e.deliver(t, e.h.CLIHeld, "alerts.cli_held", map[string]any{"runnerId": "r1", "agent": "claude",
			"cause": "auth", "strikes": strikes, "escalated": strikes >= 3, "parked": parked,
			"at": at.Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(at time.Time) {
		t.Helper()
		if err := e.deliver(t, e.h.CLIReady, "alerts.cli_ready", map[string]any{"runnerId": "r1", "agent": "claude",
			"at": at.Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	held(3, false, t0.Add(time.Hour))
	a, _ := e.active(t, key)
	if err := a.Acknowledge("u1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.Save(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	held(4, true, t0.Add(2*time.Hour))
	if a, ok := e.active(t, key); !ok || a.State != domain.StateOpen || a.Details["parked"] != "true" {
		t.Fatalf("parked alert %+v %v", a, ok)
	}
	ready(t0) // the success that preceded the holds, delivered late
	if _, ok := e.active(t, key); !ok {
		t.Fatal("a stale cli_ready resolved the alert")
	}
	ready(t0.Add(3 * time.Hour))
	if _, ok := e.active(t, key); ok {
		t.Fatal("the Owner's ready did not resolve the alert")
	}
}

// KIN-99: the reverse of KIN-88. A cli_held (at T1) delivered after the cli_ready (at T2 > T1) that ended it, with
// no alert active, opens no alert; a hold observed after the ready still does. Payloads without at behave as before.
func TestCLIHeldOlderThanTheLastReadyOpensNoAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	t0 := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	key := events.CLIDedupKey("r1", "claude")
	held := func(at string) {
		t.Helper()
		p := map[string]any{"runnerId": "r1", "agent": "claude", "cause": "auth", "strikes": 1}
		if at != "" {
			p["at"] = at
		}
		if err := e.deliver(t, e.h.CLIHeld, "alerts.cli_held", p); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(at time.Time) {
		t.Helper()
		if err := e.deliver(t, e.h.CLIReady, "alerts.cli_ready", map[string]any{"runnerId": "r1", "agent": "claude",
			"at": at.Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	ready(t0.Add(time.Hour)) // no alert yet: the ready still leaves its time behind
	held(t0.Format(time.RFC3339Nano))
	if a, ok := e.active(t, key); ok {
		t.Fatalf("a stale cli_held opened %+v", a)
	}
	held(t0.Add(time.Hour).Format(time.RFC3339Nano)) // at the ready's time: still ended
	if _, ok := e.active(t, key); ok {
		t.Fatal("a cli_held observed at the ready's time opened an alert")
	}
	ready(t0) // an older ready does not move the tombstone back
	held(t0.Add(30 * time.Minute).Format(time.RFC3339Nano))
	if _, ok := e.active(t, key); ok {
		t.Fatal("an older ready lowered the tombstone")
	}
	held("") // untimed: as before KIN-99
	if _, ok := e.active(t, key); !ok {
		t.Fatal("an untimed cli_held opened no alert")
	}
	ready(t0.Add(2 * time.Hour))
	held(t0.Add(3 * time.Hour).Format(time.RFC3339Nano)) // a newer hold opens a new alert
	if _, ok := e.active(t, key); !ok {
		t.Fatal("a cli_held after the ready opened no alert")
	}
}

// KIN-142: a used-up CLI window is one warning alert per runner, CLI, window and reset time; the optional ≥90%
// notice is an info alert of its own; both resolve after the reset.
func TestCLIUsageLimitHitRaisesAndResolves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resets := "2026-12-07T17:00:00Z"
	hit := map[string]any{"runnerId": "r1", "cli": "claude", "window": "five_hour", "level": "full", "resetsAt": resets,
		"usedPercent": 100, "at": "2026-12-07T12:00:00Z"}
	for range 2 {
		if err := e.deliver(t, e.h.CLIUsageLimitHit, "alerts.cli_usage_limit_hit", hit); err != nil {
			t.Fatal(err)
		}
	}
	key := events.CLIUsageDedupKey("full", "r1", "claude", "five_hour", resets)
	if key != "cli-usage/r1/claude/five_hour/1796662800" {
		t.Fatalf("dedup key = %q", key)
	}
	a, ok := e.active(t, key)
	if !ok || a.Kind != domain.KindCLIUsageLimitHit || a.Severity != domain.SeverityWarning || a.ProjectID != "" ||
		a.Details["cli"] != "claude" || a.Details["window"] != "five_hour" || a.Details["resetsAt"] != resets ||
		a.Details["usedPercent"] != "100" || a.Occurrences != 2 {
		t.Fatalf("alert %+v %v", a, ok)
	}
	high := map[string]any{"runnerId": "r1", "cli": "codex", "window": "seven_day", "level": "high", "resetsAt": resets,
		"usedPercent": 92.4, "at": "2026-12-07T12:00:00Z"}
	if err := e.deliver(t, e.h.CLIUsageLimitHit, "alerts.cli_usage_high", high); err != nil {
		t.Fatal(err)
	}
	if a, ok := e.active(t, events.CLIUsageDedupKey("high", "r1", "codex", "seven_day", resets)); !ok ||
		a.Kind != domain.KindCLIUsageHigh || a.Severity != domain.SeverityInfo || a.Details["usedPercent"] != "92" {
		t.Fatalf("high notice %+v %v", a, ok)
	}
	hit["at"] = "2026-12-07T17:00:30Z"
	if err := e.deliver(t, e.h.CLIUsageReset, "alerts.cli_usage_reset", hit); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.active(t, key); ok {
		t.Fatal("still active after the reset")
	}
	for _, p := range []map[string]any{{"runnerId": "r1"}, {"runnerId": "r1", "cli": "claude", "window": "w", "level": "full", "resetsAt": "soon"}} {
		if err := e.deliver(t, e.h.CLIUsageLimitHit, "alerts.cli_usage_limit_hit", p); !messaging.IsPermanent(err) {
			t.Fatalf("%v: err = %v, want permanent", p, err)
		}
	}
}

// KIN-214: a GitHub runner's alert is raised once per runner and reason and resolves on recovery.
func TestGHRunnerAlertsAreDeduplicatedAndCleared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	key := "ghrunner.suspended:abc:cpu_pressure"
	ev := map[string]any{"dedupKey": key, "kind": "suspended", "runnerId": "abc", "nodeId": "n1", "name": "kdv-n1-abc",
		"repository": "acme/app", "reason": "cpu_pressure"}
	for range 2 {
		if err := e.deliver(t, e.h.GHRunnerRaised, "alerts.ghrunner_raised", ev); err != nil {
			t.Fatal(err)
		}
	}
	a, ok := e.active(t, key)
	if !ok || a.Kind != domain.KindGHRunnerSuspended || a.Subject != "kdv-n1-abc" || a.Occurrences != 2 ||
		a.Details["reason"] != "cpu_pressure" {
		t.Fatalf("alert %+v, active %v", a, ok)
	}
	if runners, _ := a.Refs(); len(runners) != 1 || runners[0] != "n1" {
		t.Fatalf("refs %v", runners)
	}
	if err := e.deliver(t, e.h.GHRunnerCleared, "alerts.ghrunner_cleared", map[string]any{"dedupKey": key}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.active(t, key); ok {
		t.Fatal("the alert did not resolve")
	}
	ev["kind"] = "other"
	if err := e.deliver(t, e.h.GHRunnerRaised, "alerts.ghrunner_raised", ev); !messaging.IsPermanent(err) {
		t.Fatalf("unknown kind: %v", err)
	}
	if err := e.deliver(t, e.h.GHRunnerCleared, "alerts.ghrunner_cleared", map[string]any{"dedupKey": "runner/x"}); !messaging.IsPermanent(err) {
		t.Fatalf("foreign key: %v", err)
	}
}

// KIN-498: a closed decision request edits its remembered messages; a malformed event is permanent.
func TestDecisionClosedEditsItsMessages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.h.Svc.DecisionMessages = e.repo
	if err := e.repo.TrackDecisionMessage(t.Context(), app.DecisionMessage{Key: "m1", DecisionID: "D1", UserID: "u1",
		Chat: 7, Payload: app.SendPayload{ChatID: 7, Text: "x"}, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{`{`, `{"state":"answered"}`, `{"decisionId":"D1","state":"nope"}`} {
		err := e.h.DecisionClosed(t.Context(), messaging.Delivery{Topic: "telegram.decision_closed", Payload: []byte(payload)})
		if !messaging.IsPermanent(err) {
			t.Fatalf("%s: err = %v, want permanent", payload, err)
		}
	}
	ok := map[string]any{"decisionId": "D1", "taskId": "T1", "state": "answered", "label": "A", "by": "owner",
		"channel": "telegram", "at": time.Now().UTC().Format(time.RFC3339)}
	if err := e.deliver(t, e.h.DecisionClosed, "telegram.decision_closed", ok); err != nil {
		t.Fatal(err)
	}
	if m, err := e.repo.DecisionMessage(t.Context(), "m1"); err != nil || m.ClosedAt == nil {
		t.Fatalf("message %+v %v", m, err)
	}
}
