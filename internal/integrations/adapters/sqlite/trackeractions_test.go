package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func trackerRecord(key, task string, status domain.TrackerActionStatus) domain.TrackerActionRecord {
	return domain.TrackerActionRecord{Key: key, TaskID: task, StepID: "s1", Fence: 2, RunnerID: "r1", ProjectID: "p1",
		Repository: "acme/shop", OwnIssue: "KIN-1", Action: domain.TrackerAction{Index: 1, Kind: domain.TrackerComment, Issue: "KIN-1", Text: "hi"},
		Status: status, CreatedAt: t0, UpdatedAt: t0}
}

// KIN-477: an action is stored once per key; a rejected one asked for again is taken up again, a pending or applied one
// is not (idempotent by action key).
func TestTrackerActionsStore(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	if _, err := r.TrackerAction(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	created, err := r.SaveTrackerAction(ctx, trackerRecord("k1", "t1", domain.TrackerPending))
	if err != nil || !created {
		t.Fatalf("save = %v %v", created, err)
	}
	if created, err = r.SaveTrackerAction(ctx, trackerRecord("k1", "t1", domain.TrackerPending)); err != nil || created {
		t.Fatalf("repeat = %v %v", created, err)
	}
	got, err := r.TrackerAction(ctx, "k1")
	if err != nil || got.Action.Text != "hi" || got.Fence != 2 || got.Repository != "acme/shop" || got.Status != domain.TrackerPending ||
		!got.CreatedAt.Equal(t0) || got.Action.Index != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	later := t0.Add(time.Minute)
	if err := r.MarkTrackerAction(ctx, "k1", domain.TrackerRejected, "commit_not_on_branch", later); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkTrackerAction(ctx, "nope", domain.TrackerApplied, "", later); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("mark missing: %v", err)
	}
	again := trackerRecord("k1", "t1", domain.TrackerPending)
	again.Fence, again.CreatedAt, again.UpdatedAt = 3, later, later
	if created, err = r.SaveTrackerAction(ctx, again); err != nil || !created {
		t.Fatalf("retry of a rejected one = %v %v", created, err)
	}
	if got, _ = r.TrackerAction(ctx, "k1"); got.Status != domain.TrackerPending || got.Fence != 3 || got.Reason != "" {
		t.Fatalf("retried = %+v", got)
	}
	if _, err := r.SaveTrackerAction(ctx, trackerRecord("k2", "t1", domain.TrackerRejected)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveTrackerAction(ctx, trackerRecord("k3", "t2", domain.TrackerPending)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.CountTaskTrackerActions(ctx, "t1"); err != nil || n != 2 {
		t.Fatalf("count (rejected ones count too) = %d %v", n, err)
	}
	if got.OwnIssue != "KIN-1" {
		t.Fatalf("own issue = %q", got.OwnIssue)
	}
	if err := r.MarkTrackerAction(ctx, "k3", domain.TrackerPending, domain.AwaitingMerge, t0); err != nil {
		t.Fatal(err)
	}
	if w, err := r.WaitingTrackerActions(ctx, t0.Add(time.Second), 10); err != nil || len(w) != 1 || w[0].Key != "k3" {
		t.Fatalf("waiting = %+v %v", w, err)
	}
	if w, err := r.WaitingTrackerActions(ctx, t0, 10); err != nil || len(w) != 0 {
		t.Fatalf("waiting before = %+v %v", w, err)
	}
	list, err := r.TaskTrackerActions(ctx, "t1")
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v %v", list, err)
	}
}
