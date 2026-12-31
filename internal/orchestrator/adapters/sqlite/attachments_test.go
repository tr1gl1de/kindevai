package sqlite_test

import (
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/filestest"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

const png = "\x89PNG\r\n\x1a\n-pixels-"

var (
	alice = auth.Principal{UserID: "u1", Login: "alice"}
	bob   = auth.Principal{UserID: "u2", Login: "bob"}
)

// withFiles is service on a database with two projects, storing files in memory.
func withFiles(t *testing.T, lim domain.AttachmentLimits) (*app.Service, *filestest.Store, *sql.DB) {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x'), ('p3','c','C','x')"); err != nil {
		t.Fatal(err)
	}
	svc := service(d, "id")
	files := filestest.New(lim)
	svc.Attachments, svc.Files, svc.Intake = sqlite.New(d), files, files
	return svc, files, d
}

var roomy = domain.AttachmentLimits{MaxFileBytes: 1 << 10, MaxMessageBytes: 4 << 10, MaxFiles: 3}

func upload(t *testing.T, svc *app.Service, p auth.Principal, chat, name, body string) domain.Attachment {
	t.Helper()
	a, err := svc.UploadAttachment(t.Context(), p, chat, name, strings.NewReader(body))
	if err != nil {
		t.Fatalf("uploading %s: %v", name, err)
	}
	return a
}

func count(t *testing.T, d *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRowContext(t.Context(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func codeOf(err error) string {
	var ae *domain.AttachmentError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// A message of files alone is taken, its drafts become its files in the transaction that stores it, and readers of the
// chat get them with the message. A retry of the same submission sends nothing twice.
func TestMessageOfFilesAloneBindsItsDrafts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, _, d := withFiles(t, roomy)
	shot := upload(t, svc, alice, "p1", `C:\Users\me\shot.png`, png)
	log := upload(t, svc, alice, "p1", "../../etc/build.log", "line one\n")
	if shot.Name != "shot.png" || shot.Kind != "image" || shot.ContentType != "image/png" || log.Name != "build.log" || log.Kind != "text" {
		t.Fatalf("stored as %+v and %+v", shot, log)
	}
	m, replayed, err := svc.PostMessageWith(ctx, alice, "p1", "  ", "key-0001", []string{log.ID, shot.ID, shot.ID})
	if err != nil || replayed || m.Text != "" || len(m.Attachments) != 2 || m.Attachments[0].ID != shot.ID || m.Attachments[1].MessageID != m.ID {
		t.Fatalf("sent %+v replayed %v: %v", m, replayed, err)
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_attachments WHERE message_id = ?", m.ID); n != 2 {
		t.Fatalf("%d files bound", n)
	}
	again, replayed, err := svc.PostMessageWith(ctx, alice, "p1", "", "key-0001", []string{log.ID, shot.ID})
	if err != nil || !replayed || again.ID != m.ID || len(again.Attachments) != 2 {
		t.Fatalf("the retry: %+v replayed %v: %v", again, replayed, err)
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_messages"); n != 1 {
		t.Fatalf("%d messages", n)
	}
	list, _, err := svc.Messages(ctx, bob, "p1", 0, 10) // another reader of the chat
	if err != nil || len(list) != 1 || len(list[0].Attachments) != 2 || list[0].Attachments[0].Name != "shot.png" {
		t.Fatalf("read back %+v: %v", list, err)
	}
	if _, f, err := svc.OpenAttachment(ctx, bob, "p1", shot.ID); err != nil {
		t.Fatalf("a reader opens a sent file: %v", err)
	} else if b, _ := io.ReadAll(f); string(b) != png {
		t.Fatalf("content %q", b)
	}
	if err := svc.RemoveAttachment(ctx, alice, "p1", shot.ID); !errors.Is(err, domain.ErrAttachmentSent) {
		t.Fatalf("removing a sent file: %v", err)
	}
}

// Without text and without files there is no message; a file that cannot be sent takes the whole message with it.
func TestMessageIsStoredWithAllItsFilesOrNotAtAll(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, _, d := withFiles(t, roomy)
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", " \u200b ", "", nil); !errors.Is(err, domain.ErrInvalidMessage) {
		t.Fatalf("an empty message: %v", err)
	}
	mine := upload(t, svc, alice, "p1", "a.txt", "mine")
	bobs := upload(t, svc, bob, "p1", "b.txt", "bob's")
	other := upload(t, svc, alice, "p2", "c.txt", "of another chat")
	sent := upload(t, svc, alice, "p1", "d.txt", "sent before")
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "first", "", []string{sent.ID}); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"another person's draft": bobs.ID, "a draft of another chat": other.ID, "a sent file": sent.ID, "no such file": "nope"} {
		if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "look", "", []string{mine.ID, id}); !errors.Is(err, domain.ErrUnknownAttachment) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_messages"); n != 1 {
		t.Fatalf("%d messages: a refused one was stored", n)
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_attachments WHERE message_id IS NULL"); n != 3 {
		t.Fatalf("%d drafts left: a refused message took one", n)
	}
	// More files than a message carries.
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "look", "", []string{"a", "b", "c", "d"}); codeOf(err) != domain.AttachmentTooManyFiles {
		t.Fatalf("four files: %v", err)
	}
}

// A draft is its uploader's alone, in the chat it was uploaded to.
func TestDraftIsItsUploadersOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, files, _ := withFiles(t, roomy)
	a := upload(t, svc, alice, "p1", "a.txt", "secret draft")
	if _, _, err := svc.OpenAttachment(ctx, bob, "p1", a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another person opens it: %v", err)
	}
	if err := svc.RemoveAttachment(ctx, bob, "p1", a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another person removes it: %v", err)
	}
	if _, _, err := svc.OpenAttachment(ctx, alice, "p2", a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("through another chat: %v", err)
	}
	if _, _, err := svc.OpenAttachment(ctx, alice, domain.MainChat(alice.UserID), a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("through the main chat: %v", err)
	}
	if _, f, err := svc.OpenAttachment(ctx, alice, "p1", a.ID); err != nil {
		t.Fatalf("its uploader: %v", err)
	} else {
		_ = f.Close()
	}
	if err := svc.RemoveAttachment(ctx, alice, "p1", a.ID); err != nil {
		t.Fatal(err)
	}
	if got := files.Names(); len(got) != 0 {
		t.Fatalf("left on disk %v", got)
	}
	if err := svc.RemoveAttachment(ctx, alice, "p1", a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removing it twice: %v", err)
	}
}

// The bounds: files and bytes of one message, a person's drafts over all chats, the type by the bytes.
func TestUploadKeepsTheLimits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, files, d := withFiles(t, domain.AttachmentLimits{MaxFileBytes: 10, MaxMessageBytes: 20, MaxFiles: 3})
	try := func(p auth.Principal, chat, name, body string) string {
		_, err := svc.UploadAttachment(ctx, p, chat, name, strings.NewReader(body))
		if err != nil && codeOf(err) == "" {
			t.Fatalf("%s: %v", name, err)
		}
		return codeOf(err)
	}
	if got := try(alice, "p1", "big.txt", "01234567890"); got != domain.AttachmentFileTooLarge {
		t.Fatalf("over the file size: %q", got)
	}
	if got := try(alice, "p1", "empty.txt", ""); got != domain.AttachmentEmpty {
		t.Fatalf("empty: %q", got)
	}
	if got := try(alice, "p1", "photo.png", "MZ\x00\x01\x02"); got != domain.AttachmentUnsupported { // the name says an image, the bytes do not
		t.Fatalf("a binary named .png: %q", got)
	}
	for _, name := range []string{"1.txt", "2.txt"} {
		if got := try(alice, "p1", name, "0123456789"); got != "" {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := try(alice, "p1", "3.txt", "x"); got != domain.AttachmentMessageTooLarge {
		t.Fatalf("over the message's bytes: %q", got)
	}
	// Bob has his own drafts in the chat; the fourth of his is one too many.
	for _, name := range []string{"1", "2", "3"} {
		if got := try(bob, "p1", name, "x"); got != "" {
			t.Fatalf("bob's %s: %q", name, got)
		}
	}
	if got := try(bob, "p1", "4", "x"); got != domain.AttachmentTooManyFiles {
		t.Fatalf("a fourth draft: %q", got)
	}
	// Alice's drafts over all chats: two messages' worth.
	for _, name := range []string{"1.txt", "2.txt"} {
		if got := try(alice, "p2", name, "0123456789"); got != "" {
			t.Fatalf("p2 %s: %q", name, got)
		}
	}
	if got := try(alice, "p3", "more.txt", "x"); got != domain.AttachmentDraftsTooLarge {
		t.Fatalf("drafts over all chats: %q", got)
	}
	files.Quota = 1
	if got := try(bob, "p2", "q.txt", "x"); got != domain.AttachmentQuotaExceeded {
		t.Fatalf("a full installation: %q", got)
	}
	// Nothing of a refused upload is left: seven files and seven rows.
	if n := count(t, d, "SELECT count(*) FROM orchestrator_attachments"); n != 7 || len(files.Names()) != 7 {
		t.Fatalf("%d rows, files %v", n, files.Names())
	}
}

// The sweep removes drafts never sent and files without a row; the history's retention takes a message's files with it.
func TestSweepRemovesStaleDraftsAndFilesWithoutARow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, files, d := withFiles(t, roomy)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	svc.Now, files.Now = clock, clock
	stale := upload(t, svc, alice, "p1", "stale.txt", "never sent")
	kept := upload(t, svc, alice, "p1", "kept.txt", "sent")
	pruned := upload(t, svc, alice, "p1", "pruned.txt", "sent, then pruned")
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "one", "", []string{pruned.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddAssistantMessage(ctx, "p1", "answered", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "two", "", []string{kept.ID}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.SweepAttachments(ctx); err != nil || n != 0 {
		t.Fatalf("a sweep right away removed %d: %v", n, err)
	}
	now = now.Add(23 * time.Hour)
	fresh := upload(t, svc, bob, "p1", "fresh.txt", "an hour old at the sweep")
	files.Put(kept.SessionID, "upload.part", []byte("half"), now.Add(-2*time.Hour))
	files.Put("gone-session", "orphan", []byte("its chat is gone"), now.Add(-2*time.Hour))
	files.Put(kept.SessionID, "young.part", []byte("being written"), now.Add(2*time.Hour)) // written when the sweep runs
	// The history's retention (the store's own statement): the answered message goes, the reply and the open one stay.
	if n, err := sqlite.New(d).PruneMessages(ctx, "p1", 1, 100); err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_attachments WHERE id = ?", pruned.ID); n != 0 {
		t.Fatal("the pruned message's file kept its row")
	}
	now = now.Add(2 * time.Hour) // the first drafts are 25 hours old
	n, err := svc.SweepAttachments(ctx)
	if err != nil || n != 4 {
		t.Fatalf("swept %d: %v", n, err)
	}
	want := []string{kept.SessionID + "/" + fresh.ID, kept.SessionID + "/" + kept.ID}
	got := files.Names()
	if len(got) != 3 || !contains(got, want[0]) || !contains(got, want[1]) || !contains(got, kept.SessionID+"/young.part") {
		t.Fatalf("left %v", got)
	}
	if n := count(t, d, "SELECT count(*) FROM orchestrator_attachments WHERE id = ?", stale.ID); n != 0 {
		t.Fatal("the stale draft kept its row")
	}
	if n, err := svc.SweepAttachments(ctx); err != nil || n != 0 {
		t.Fatalf("a second sweep removed %d: %v", n, err)
	}
	// A project that is deleted takes its chat and the rows along; the files follow with the next sweep.
	if _, err := d.ExecContext(ctx, "DELETE FROM projects WHERE id = 'p1'"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if n, err := svc.SweepAttachments(ctx); err != nil || n != 3 || len(files.Names()) != 0 {
		t.Fatalf("after the project: swept %d, left %v: %v", n, files.Names(), err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// A run's file is opened only once it was sent, and the stored bytes count every file.
func TestStoredFilesForRunsAndTheQuota(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, _, _ := withFiles(t, roomy)
	draft := upload(t, svc, alice, "p1", "a.txt", "12345")
	if _, _, err := svc.OpenStoredAttachment(ctx, draft.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a draft for a run: %v", err)
	}
	if _, _, err := svc.PostMessageWith(ctx, alice, "p1", "", "", []string{draft.ID}); err != nil {
		t.Fatal(err)
	}
	a, f, err := svc.OpenStoredAttachment(ctx, draft.ID)
	if err != nil || a.Size != 5 || a.Chat != "p1" {
		t.Fatalf("%+v: %v", a, err)
	}
	_ = f.Close()
	upload(t, svc, alice, "p2", "b.txt", "123")
	if n, err := svc.StoredAttachmentBytes(ctx); err != nil || n != 8 {
		t.Fatalf("stored %d: %v", n, err)
	}
}
