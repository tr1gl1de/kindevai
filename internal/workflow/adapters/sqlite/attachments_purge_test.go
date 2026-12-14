package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-229): the sweep finds tasks in a terminal state past the grace period with live sent files, and sent
// files past the maximum age; a purge marks rows once (idempotent), keeps name, size and digest, frees the quota and
// leaves the stored file to the orphan sweep.
func TestAttachmentPurgeQueries(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	tasks := map[string]domain.TaskState{"open": domain.TaskCreated, "done": domain.TaskCompleted,
		"failed": domain.TaskFailed, "cancelled": domain.TaskCancelled}
	for id, st := range tasks {
		task, err := domain.NewTask(id, "p1", id, "", "u1", t0)
		if err != nil {
			t.Fatal(err)
		}
		task.State = st
		if err := r.CreateTask(ctx, &task); err != nil {
			t.Fatal(err)
		}
		m := domain.DiscussionMessage{ID: "m-" + id, TaskID: id, Role: domain.RoleUser, Author: "u1", PlanRevision: 1,
			Text: "x", Status: domain.MessagePending, SentAt: t0, CreatedAt: t0, UpdatedAt: t0}
		if err := r.CreateMessage(ctx, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"sent", "draft"} {
			a := domain.Attachment{ID: id + "-" + k, TaskID: id, UploadedBy: "u1", Name: k + ".txt", Size: 10,
				ContentType: "text/plain", Kind: domain.AttachmentText, SHA256: "ab", CreatedAt: t0}
			if err := r.CreateAttachment(ctx, &a); err != nil {
				t.Fatal(err)
			}
			if k == "sent" {
				if err := r.BindAttachments(ctx, []string{a.ID}, m.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	terminal := []domain.TaskState{domain.TaskCompleted, domain.TaskFailed, domain.TaskCancelled}
	got, err := r.FinishedTasksWithFiles(ctx, terminal, t0.Add(time.Minute), t0.Add(time.Hour), 10)
	if err != nil || len(got) != 3 {
		t.Fatalf("finished tasks %v %v", got, err)
	}
	for _, id := range got {
		if !tasks[id].Terminal() {
			t.Fatalf("%s listed", id)
		}
	}
	if got, err := r.FinishedTasksWithFiles(ctx, terminal, t0, t0.Add(time.Hour), 10); err != nil || len(got) != 0 {
		t.Fatalf("within the grace %v %v", got, err)
	}
	// KIN-256: FAILED tasks have their own grace, so the sweep asks for them apart.
	if got, err := r.FinishedTasksWithFiles(ctx, []domain.TaskState{domain.TaskFailed}, t0.Add(time.Minute), t0.Add(time.Hour), 10); err != nil ||
		len(got) != 1 || got[0] != "failed" {
		t.Fatalf("failed tasks %v %v", got, err)
	}
	if got, err := r.FinishedTasksWithFiles(ctx, nil, t0.Add(time.Minute), t0.Add(time.Hour), 10); err != nil || len(got) != 0 {
		t.Fatalf("no states %v %v", got, err)
	}
	old, err := r.ExpiredAttachments(ctx, t0.Add(time.Minute), t0.Add(time.Hour), 10)
	if err != nil || len(old) != 4 {
		t.Fatalf("expired %v %v", old, err)
	}
	at := t0.Add(2 * time.Hour)
	if n, err := r.PurgeAttachments(ctx, []string{"done-sent", "done-draft"}, domain.PurgeTaskFinished, at); err != nil || n != 2 {
		t.Fatalf("purge %d %v", n, err)
	}
	if n, err := r.PurgeAttachments(ctx, []string{"done-sent"}, domain.PurgeDeleted, at.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("purged twice %d %v", n, err)
	}
	a, err := r.Attachment(ctx, "done-sent")
	if err != nil || !a.PurgedAt.Equal(at) || a.PurgeReason != domain.PurgeTaskFinished || a.Name != "sent.txt" || a.Size != 10 ||
		a.SHA256 != "ab" || !a.Purged() {
		t.Fatalf("purged row %+v %v", a, err)
	}
	if got, _ := r.FinishedTasksWithFiles(ctx, terminal, t0.Add(time.Minute), t0.Add(time.Hour), 10); len(got) != 2 {
		t.Fatalf("a purged task listed again %v", got)
	}
	if n, err := r.AttachmentBytes(ctx); err != nil || n != 60 {
		t.Fatalf("quota counts purged files: %d %v", n, err)
	}
	if drafts, _ := r.DraftAttachments(ctx, "done", "u1"); len(drafts) != 0 {
		t.Fatalf("a purged draft listed %v", drafts)
	}
	// The orphan sweep removes a purged attachment's file left behind.
	if known, err := r.AttachmentIDs(ctx, []string{"done-sent", "open-sent"}); err != nil || known["done-sent"] || !known["open-sent"] {
		t.Fatalf("known %v %v", known, err)
	}
}
