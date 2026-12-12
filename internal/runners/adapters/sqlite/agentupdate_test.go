package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// KIN-259: the agent updates the Control Plane issued, per runner; an outcome finishes one.
func TestAgentUpdateLog(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	r := sqlite.New(d)
	runnerWith(t, r, "r1", true)
	runnerWith(t, r, "r2", true)
	ctx := t.Context()
	if got, err := r.AgentUpdateRequest(ctx, "r1", "q1"); got != nil || err != nil {
		t.Fatalf("never issued: %+v, %v", got, err)
	}
	want := domain.AgentUpdateRequest{RequestID: "q1", RunnerID: "r1", From: "1.4.0", To: "1.5.0", RequestedAt: t0}
	if err := r.RecordAgentUpdate(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := r.AgentUpdateRequest(ctx, "r1", "q1")
	if err != nil || got == nil || got.From != "1.4.0" || got.To != "1.5.0" || !got.RequestedAt.Equal(t0) ||
		got.Status != "" || got.FinishedAt != nil {
		t.Fatalf("AgentUpdateRequest = %+v, %v", got, err)
	}
	if other, _ := r.AgentUpdateRequest(ctx, "r2", "q1"); other != nil {
		t.Fatal("another runner's request matched")
	}
	at := t0.Add(time.Minute)
	if err := r.FinishAgentUpdate(ctx, "r1", "q1", "rolled_back", at); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishAgentUpdate(ctx, "r1", "q1", "failed", at.Add(time.Minute)); err != nil { // the latest status, the first time
		t.Fatal(err)
	}
	got, _ = r.AgentUpdateRequest(ctx, "r1", "q1")
	if got.Status != "failed" || got.FinishedAt == nil || !got.FinishedAt.Equal(at) {
		t.Fatalf("finished %+v", got)
	}
	// Requests older than 90 days are dropped when the runner gets a new one.
	if err := r.RecordAgentUpdate(ctx, domain.AgentUpdateRequest{RequestID: "q2", RunnerID: "r1", From: "1.5.0", To: "1.6.0",
		RequestedAt: t0.Add(91 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if old, _ := r.AgentUpdateRequest(ctx, "r1", "q1"); old != nil {
		t.Fatal("an old request was kept")
	}
}

// KIN-257: the latest request of each runner that has no outcome and was requested since the cut-off.
func TestPendingAgentUpdates(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	r := sqlite.New(d)
	runnerWith(t, r, "r1", true)
	runnerWith(t, r, "r2", true)
	ctx := t.Context()
	for _, u := range []domain.AgentUpdateRequest{
		{RequestID: "a", RunnerID: "r1", From: "1.4.0", To: "1.5.0", RequestedAt: t0},
		{RequestID: "b", RunnerID: "r1", From: "1.4.0", To: "1.5.0", RequestedAt: t0.Add(time.Minute)},
		{RequestID: "c", RunnerID: "r2", From: "1.4.0", To: "1.5.0", RequestedAt: t0.Add(-time.Hour)},
	} {
		if err := r.RecordAgentUpdate(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	since := t0.Add(-time.Minute)
	all, err := r.PendingAgentUpdates(ctx, since)
	if err != nil || len(all) != 1 || all["r1"].RequestID != "b" || all["r1"].To != "1.5.0" {
		t.Fatalf("PendingAgentUpdates = %+v, %v", all, err)
	}
	if p, err := r.PendingAgentUpdate(ctx, "r1", since); err != nil || p == nil || p.RequestID != "b" {
		t.Fatalf("PendingAgentUpdate = %+v, %v", p, err)
	}
	if p, _ := r.PendingAgentUpdate(ctx, "r2", since); p != nil {
		t.Fatalf("outside the window: %+v", p)
	}
	if err := r.FinishAgentUpdate(ctx, "r1", "b", "failed", t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.PendingAgentUpdate(ctx, "r1", since); p == nil || p.RequestID != "a" {
		t.Fatalf("after b finished: %+v", p)
	}
}
