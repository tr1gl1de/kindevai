package sqlite_test

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-123): attachment rows round-trip, drafts bind once to a message, the quota sums every row, and the rows
// go with their task (cascade) and with their message.
func TestAttachmentsRoundTripBindAndCascade(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	for _, id := range []string{"t1", "t2"} {
		task, err := domain.NewTask(id, "p1", "Login", "", "u1", t0)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.CreateTask(ctx, &task); err != nil {
			t.Fatal(err)
		}
	}
	att := func(id, task string, size int64) domain.Attachment {
		a := domain.Attachment{ID: id, TaskID: task, UploadedBy: "u1", Name: id + ".png", Size: size, ContentType: "image/png",
			Kind: domain.AttachmentImage, SHA256: "ab", CreatedAt: t0}
		if err := r.CreateAttachment(ctx, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a1, a2 := att("a1", "t1", 10), att("a2", "t1", 20)
	att("a3", "t2", 5)
	if err := r.CreateAttachment(ctx, &domain.Attachment{ID: "x", TaskID: "nope", UploadedBy: "u", Name: "n", Size: 1,
		ContentType: "c", Kind: domain.AttachmentText, SHA256: "s", CreatedAt: t0}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
	if got, err := r.Attachment(ctx, "a1"); err != nil || got != a1 {
		t.Fatalf("round trip %+v %v", got, err)
	}
	if n, err := r.AttachmentBytes(ctx); err != nil || n != 35 {
		t.Fatalf("bytes %d %v", n, err)
	}
	drafts, err := r.DraftAttachments(ctx, "t1", "u1")
	if err != nil || len(drafts) != 2 {
		t.Fatalf("drafts %v %v", drafts, err)
	}
	m := domain.DiscussionMessage{ID: "m1", TaskID: "t1", Role: domain.RoleUser, Author: "u1", PlanRevision: 1, Text: "x",
		Status: domain.MessagePending, SentAt: t0, CreatedAt: t0, UpdatedAt: t0}
	if err := r.CreateMessage(ctx, &m); err != nil {
		t.Fatal(err)
	}
	if err := r.BindAttachments(ctx, []string{a1.ID, a2.ID}, "m1"); err != nil {
		t.Fatal(err)
	}
	if err := r.BindAttachments(ctx, []string{a1.ID}, "m1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("bound twice: %v", err)
	}
	byMsg, err := r.MessageAttachments(ctx, "t1")
	if err != nil || len(byMsg["m1"]) != 2 || byMsg["m1"][0].MessageID != "m1" {
		t.Fatalf("by message %+v %v", byMsg, err)
	}
	if drafts, _ := r.DraftAttachments(ctx, "t1", "u1"); len(drafts) != 0 {
		t.Fatalf("still drafts %v", drafts)
	}
	// The sweep deletes drafts only: one sent meanwhile stays.
	if ok, err := r.DeleteDraft(ctx, a1.ID); err != nil || ok {
		t.Fatalf("a sent attachment deleted as a draft: %v %v", ok, err)
	}
	if n, err := r.UserDraftBytes(ctx, "u1"); err != nil || n != 5 {
		t.Fatalf("user drafts %d %v", n, err)
	}
	if _, err := d.ExecContext(ctx, "DELETE FROM plan_discussion_messages WHERE id = 'm1'"); err != nil {
		t.Fatal(err)
	}
	if known, err := r.AttachmentIDs(ctx, []string{"a1", "a2", "a3"}); err != nil || len(known) != 1 || !known["a3"] {
		t.Fatalf("after the message %v %v", known, err)
	}
	if _, err := d.ExecContext(ctx, "DELETE FROM tasks WHERE id = 't2'"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Attachment(ctx, "a3"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after the task: %v", err)
	}
}
