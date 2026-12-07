package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// KIN-144: task notices are stored once per key, read back in id order, folded, sent and counted per message key,
// and purged once sent or dropped long enough ago.
func TestTaskNoticesLifecycle(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	ev := domain.TaskEvent{Kind: domain.TaskEventArtifacts, Count: 2, Names: []string{"a.md", "b.zip"}}
	for _, k := range []string{"k1", "k2", "k1", "k3"} {
		n := domain.TaskNotice{Key: k, UserID: "u1", TaskID: "T1", ProjectID: "p1", Title: "Fix", Event: ev, CreatedAt: t0}
		if err := r.AddTaskNotice(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := r.PendingTaskNotices(ctx, 10)
	if err != nil || len(ns) != 3 || ns[0].Key != "k1" || ns[2].Key != "k3" {
		t.Fatalf("pending = %+v, %v", ns, err)
	}
	if got := ns[0]; got.Title != "Fix" || got.Event.Count != 2 || got.Event.Names[1] != "b.zip" || !got.CreatedAt.Equal(t0) ||
		got.UserID != "u1" || got.TaskID != "T1" || got.ProjectID != "p1" {
		t.Fatalf("notice = %+v", got)
	}
	if err := r.MarkTaskNotices(ctx, []int64{ns[0].ID, ns[1].ID}, app.NoticeSent, "m1", t0); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkTaskNotices(ctx, []int64{ns[2].ID}, app.NoticeFolded, "", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := r.TaskMessagesSince(ctx, "u1", t0.Add(-time.Minute)); err != nil || n != 1 {
		t.Fatalf("messages = %d, %v", n, err)
	}
	if n, _ := r.TaskMessagesSince(ctx, "u1", t0.Add(time.Minute)); n != 0 {
		t.Fatalf("messages after = %d", n)
	}
	folded, err := r.FoldedTaskNotices(ctx)
	if err != nil || len(folded["u1"]) != 1 || folded["u1"][0].ID != ns[2].ID || folded["u1"][0].ProjectID != "p1" {
		t.Fatalf("folded = %v, %v", folded, err)
	}
	if left, _ := r.PendingTaskNotices(ctx, 10); len(left) != 0 {
		t.Fatalf("still pending = %+v", left)
	}
	if n, err := r.DeleteTaskNotices(ctx, t0.Add(time.Hour), 1); err != nil || n != 1 {
		t.Fatalf("batch delete = %d, %v", n, err)
	}
	if n, _ := r.DeleteTaskNotices(ctx, t0.Add(time.Hour), 10); n != 1 {
		t.Fatalf("second batch = %d (the folded one stays)", n)
	}
	if err := r.MarkTaskNotices(ctx, nil, app.NoticeDropped, "", t0); err != nil {
		t.Fatalf("empty mark: %v", err)
	}
}

// Review: an unreadable row is dropped instead of failing every flush.
func TestMalformedTaskNoticeIsDropped(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, `INSERT INTO task_notices (key, user_id, task_id, project_id, title, event_json, state,
		created_at, updated_at) VALUES ('bad', 'u1', 'T1', 'p1', 't', '{', 'pending', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := r.AddTaskNotice(ctx, domain.TaskNotice{Key: "ok", UserID: "u1", TaskID: "T1", ProjectID: "p1", Title: "t",
		Event: domain.TaskEvent{Kind: domain.TaskEventMerged}, CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	ns, err := r.PendingTaskNotices(ctx, 10)
	if err != nil || len(ns) != 1 || ns[0].Key != "ok" {
		t.Fatalf("pending = %+v, %v", ns, err)
	}
	var state string
	if err := d.QueryRowContext(ctx, "SELECT state FROM task_notices WHERE key = 'bad'").Scan(&state); err != nil || state != "dropped" {
		t.Fatalf("bad row = %q, %v", state, err)
	}
}
