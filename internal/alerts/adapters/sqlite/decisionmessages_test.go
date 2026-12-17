package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// KIN-498: a decision message is remembered once per key with its payload, gets its Telegram message id when sent,
// is listed open until its request closes, keeps the poller busy while open and is purged after the retention.
func TestDecisionMessagesLifecycle(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	p := app.SendPayload{ChatID: 100, Text: "Fix\n• q", Button: "Open task", StartParam: "task_T1", Stacked: true, Track: true,
		Actions: []app.CallbackAction{{Text: "A", Data: "dq:x"}}}
	for _, k := range []string{"m1", "m2", "m1"} {
		if err := r.TrackDecisionMessage(ctx, app.DecisionMessage{Key: k, DecisionID: "D1", UserID: "u1", Chat: 100,
			Lang: domain.LangRU, Payload: p, CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.TrackDecisionMessage(ctx, app.DecisionMessage{Key: "m3", DecisionID: "D2", UserID: "u1", Chat: 100,
		Lang: domain.LangEN, Payload: p, CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if open, err := r.AnyOpenDecisionMessage(ctx, t0.Add(-time.Hour)); err != nil || !open {
		t.Fatalf("open = %v, %v", open, err)
	}
	if err := r.DecisionMessageSent(ctx, "m1", 555); err != nil {
		t.Fatal(err)
	}
	m, err := r.DecisionMessage(ctx, "m1")
	if err != nil || m.MessageID != 555 || m.Chat != 100 || m.Lang != domain.LangRU || m.Payload.Text != p.Text ||
		m.Payload.StartParam != "task_T1" || len(m.Payload.Actions) != 1 || !m.CreatedAt.Equal(t0) || m.ClosedAt != nil {
		t.Fatalf("message = %+v, %v", m, err)
	}
	if _, err := r.DecisionMessage(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	ms, err := r.OpenDecisionMessages(ctx, "D1")
	if err != nil || len(ms) != 2 || ms[0].Key != "m1" || ms[1].Key != "m2" {
		t.Fatalf("open D1 = %+v, %v", ms, err)
	}
	for _, d := range []string{"D1", "D2"} {
		if err := r.CloseDecisionMessages(ctx, d, t0.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if ms, _ := r.OpenDecisionMessages(ctx, "D1"); len(ms) != 0 {
		t.Fatalf("still open %+v", ms)
	}
	if open, err := r.AnyOpenDecisionMessage(ctx, t0.Add(-time.Hour)); err != nil || open {
		t.Fatalf("open after closing = %v, %v", open, err)
	}
	// Closed rows stay readable for the edit; the sender may still record the id of a message sent late.
	if err := r.DecisionMessageSent(ctx, "m2", 556); err != nil {
		t.Fatal(err)
	}
	if m, _ := r.DecisionMessage(ctx, "m2"); m.MessageID != 556 || m.ClosedAt == nil || !m.ClosedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("closed message %+v", m)
	}
	if n, err := r.DeleteDecisionMessages(ctx, t0.Add(time.Second), 2); err != nil || n != 2 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	if n, err := r.DeleteDecisionMessages(ctx, t0.Add(time.Second), 2); err != nil || n != 1 {
		t.Fatalf("deleted %d, %v", n, err)
	}
}

// KIN-498: an open message older than the window does not keep the poller busy.
func TestOldOpenDecisionMessagesDoNotKeepThePollerBusy(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	if err := r.TrackDecisionMessage(t.Context(), app.DecisionMessage{Key: "m1", DecisionID: "D1", UserID: "u1", Chat: 1,
		Payload: app.SendPayload{ChatID: 1, Text: "x"}, CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if open, err := r.AnyOpenDecisionMessage(t.Context(), t0.Add(time.Second)); err != nil || open {
		t.Fatalf("open = %v, %v", open, err)
	}
}
