package main

import (
	"context"
	"errors"
	"io"
	"time"

	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/runnerfiles"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Files of the orchestrator's chat messages. The orchestrator keeps their rows; the files are received through the
// workflow under the plan chat's rules (the type from the bytes, the size limit, the upload slots, the one quota) into
// <data>/artifacts/chat-attachments, which `ai-platform export` archives with the rest of the artifacts tree. The run
// that answers a message gets its files the way a planner gets the plan chat's: execution.assign names them, each with
// a download token bound to the runner and the attempt, and the runner fetches them from GET /runner/attachments/{id}
// while that attempt is current.

// orchestratorFilesDir is the chat files' directory below the data directory, one directory per chat session; beside
// the plan chat's and the cards', whose sweeps never see it.
const orchestratorFilesDir = "artifacts/chat-attachments"

// wireOrchestratorAttachments turns on the files of chat messages. Call after wireAttachments (the workflow's intake
// and the runners' download endpoint) and wireOrchestratorRuns.
func wireOrchestratorAttachments(svc *orchapp.Service, runs *orchapp.Runs, wf *workflowapp.Service, inst *bootstrap.Installation,
	files *runnerfiles.Handler) {
	store := attachfs.Store{Root: inst.Dir.Join(orchestratorFilesDir)}
	svc.Attachments, svc.Files, svc.Intake = orchdb.New(inst.DB), orchestratorFileStore{store}, orchestratorIntake{wf: wf, store: store}
	wf.ChatFiles = orchestratorChatFiles{svc}
	files.Attachments = orchestratorRunnerFiles{Attachments: files.Attachments, runs: runs}
}

// orchestratorFileStore is the chat files' store over an attachment file store.
type orchestratorFileStore struct{ files attachfs.Store }

func (s orchestratorFileStore) Open(sessionID, id string) (io.ReadSeekCloser, error) {
	return s.files.Open(sessionID, id)
}
func (s orchestratorFileStore) Remove(sessionID, name string) error {
	return s.files.Remove(sessionID, name)
}
func (s orchestratorFileStore) Walk(fn func(sessionID, name string, mod time.Time) error) error {
	return s.files.Walk(fn)
}

// orchestratorIntake receives a chat's file through the workflow: its limits are the plan chat's.
type orchestratorIntake struct {
	wf    *workflowapp.Service
	store attachfs.Store
}

func (in orchestratorIntake) Limits() orchdomain.AttachmentLimits {
	l := in.wf.AttachmentLimitsInUse()
	return orchdomain.AttachmentLimits{MaxFileBytes: l.MaxFileBytes, MaxMessageBytes: l.MaxMessageBytes, MaxFiles: l.MaxFiles}
}

func (in orchestratorIntake) Receive(ctx context.Context, userID, sessionID, id, name string, body io.Reader) (orchapp.StoredFile, func(), error) {
	f, release, err := in.wf.ReceiveFile(ctx, userID, name, body, func(r io.Reader, max int64) (int64, string, error) {
		return in.store.Write(ctx, sessionID, id, r, max)
	})
	var refused *workflowdomain.AttachmentError
	switch {
	case errors.As(err, &refused):
		return orchapp.StoredFile{}, nil, &orchdomain.AttachmentError{Code: refused.Code, Limit: refused.Limit, Message: refused.Error()}
	case errors.Is(err, workflowapp.ErrAttachmentsUnavailable):
		return orchapp.StoredFile{}, nil, orchdomain.ErrAttachmentsOff
	case err != nil:
		return orchapp.StoredFile{}, nil, err
	}
	return orchapp.StoredFile{Name: f.Name, ContentType: f.ContentType, Kind: string(f.Kind), Size: f.Size, SHA256: f.SHA256}, release, nil
}

// orchestratorChatFiles is the workflow's view of the chats' files: the quota and the runners' download.
type orchestratorChatFiles struct{ svc *orchapp.Service }

func (c orchestratorChatFiles) OpenChatFile(ctx context.Context, id string) (workflowdomain.Attachment, io.ReadSeekCloser, error) {
	a, f, err := c.svc.OpenStoredAttachment(ctx, id)
	if errors.Is(err, orchdomain.ErrNotFound) {
		return workflowdomain.Attachment{}, nil, workflowdomain.ErrNotFound
	}
	if err != nil {
		return workflowdomain.Attachment{}, nil, err
	}
	return runFile(a), f, nil
}

func (c orchestratorChatFiles) ChatFileBytes(ctx context.Context) (int64, error) {
	return c.svc.StoredAttachmentBytes(ctx)
}

// runFile is a chat's file as an assignment names it.
func runFile(a orchdomain.Attachment) workflowdomain.Attachment {
	return workflowdomain.Attachment{ID: a.ID, MessageID: a.MessageID, UploadedBy: a.UploadedBy, Name: a.Name, Size: a.Size,
		ContentType: a.ContentType, Kind: workflowdomain.AttachmentKind(a.Kind), SHA256: a.SHA256, CreatedAt: a.CreatedAt}
}

func runFiles(list []orchdomain.Attachment) []workflowdomain.Attachment {
	out := make([]workflowdomain.Attachment, 0, len(list))
	for _, a := range list {
		out = append(out, runFile(a))
	}
	return out
}

// orchestratorRunnerFiles answers the runners' download endpoint for the orchestrator's runs: whether the attempt is
// current is the run loop's to say, as for every other event of such a run. The files themselves are found by the
// workflow (its ChatFiles).
type orchestratorRunnerFiles struct {
	runnerfiles.Attachments
	runs *orchapp.Runs
}

func (o orchestratorRunnerFiles) CurrentAttempt(ctx context.Context, step, runnerID string, fence int64) error {
	if orchStep(step) {
		return o.runs.Check(step, runnerID, fence)
	}
	return o.Attachments.CurrentAttempt(ctx, step, runnerID, fence)
}
