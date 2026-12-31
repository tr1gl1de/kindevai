package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeChatFiles are the orchestrator chats' files as the workflow sees them.
type fakeChatFiles struct {
	sent  map[string]domain.Attachment
	bytes int64
}

func (f fakeChatFiles) OpenChatFile(_ context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	a, ok := f.sent[id]
	if !ok {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	return a, nopSeekCloser{bytes.NewReader([]byte("chat file"))}, nil
}

func (f fakeChatFiles) ChatFileBytes(context.Context) (int64, error) { return f.bytes, nil }

// A one-off run carries the files of the messages it answers to the runner and stays what it was: a read-only chat
// assignment without a task, a scope, a bypass or a test command. Without files it carries none.
func TestOneOffRunCarriesItsFilesAndStaysReadOnly(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	e.pool.set("p1", chatRunner("r1"))
	files := []domain.Attachment{{ID: "f1", Name: "shot.png", Size: 9, SHA256: "aa", Kind: domain.AttachmentImage},
		{ID: "f2", Name: "run me.sh", Size: 5, SHA256: "bb", Kind: domain.AttachmentText}}
	if _, ok, err := e.svc.PlaceOneOff(t.Context(), OneOffRun{ProjectID: "p1", StepID: "orch-1", Fence: 7, Prompt: "hello", Attachments: files}); err != nil || !ok {
		t.Fatalf("not placed: %v", err)
	}
	as := e.chatAssigned()
	if len(as) != 1 {
		t.Fatalf("assigned %+v", as)
	}
	a := as[0]
	if len(a.Attachments) != 2 || a.Attachments[0].ID != "f1" || a.Attachments[1].Name != "run me.sh" {
		t.Fatalf("files %+v", a.Attachments)
	}
	if a.Role != RoleChat || a.TaskID != "" || len(a.Scope) != 0 || a.TestCommand != "" || a.BypassPermissions || a.MaxTokens == 0 || a.Prompt != "hello" {
		t.Fatalf("the files changed the assignment: %+v", a)
	}
	if _, ok, err := e.svc.PlaceOneOff(t.Context(), OneOffRun{ProjectID: "p1", StepID: "orch-2", Fence: 8, Prompt: "hello"}); err != nil || !ok {
		t.Fatalf("not placed: %v", err)
	}
	if as := e.chatAssigned(); len(as) != 1 || len(as[0].Attachments) != 0 {
		t.Fatalf("a run without files got some: %+v", as)
	}
}

// The chats' files count against the one quota every upload shares, and a runner's download finds them after the plan
// chat's and the cards'.
func TestChatFilesShareTheQuotaAndTheDownload(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	lim := domain.AttachmentLimits{MaxFileBytes: 100, MaxMessageBytes: 100, MaxFiles: 1, Quota: 1000}
	s := &Service{Attachments: draftBytes{stored: 100}, Uploads: NewUploadGate(), AttachmentLimits: lim,
		CardFiles: fakeCardFiles{bytes: 400}, ChatFiles: fakeChatFiles{bytes: 400}}
	if n, err := s.storedBytes(ctx); err != nil || n != 900 {
		t.Fatalf("stored %d: %v", n, err)
	}
	release, err := s.reserveUpload(ctx, "u1", lim)
	if err != nil {
		t.Fatalf("room for one more file: %v", err)
	}
	release()
	s.ChatFiles = fakeChatFiles{bytes: 401}
	if _, err := s.reserveUpload(ctx, "u1", lim); attachmentCode(err) != domain.AttachmentQuotaExceeded {
		t.Fatalf("over the quota with the chats' files: %v", err)
	}
	s.ChatFiles = fakeChatFiles{sent: map[string]domain.Attachment{"chat1": {ID: "chat1", Name: "a.png", Size: 9}}}
	a, f, err := s.otherFile(ctx, "chat1")
	if err != nil || a.ID != "chat1" {
		t.Fatalf("a chat's file: %+v %v", a, err)
	}
	_ = f.Close()
	if _, _, err := s.otherFile(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown file: %v", err)
	}
	if _, _, err := (&Service{}).otherFile(ctx, "chat1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("without the chats' files: %v", err)
	}
}
