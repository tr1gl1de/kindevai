// Package workflowfiles connects card attachments (KIN-250) with the workflow context's plan chat attachments
// (KIN-123/124/229): the tracker receives a card's file through the workflow's app API (sniffed type, per-file
// limit, the shared upload slots and quota) into the attachment file store, and the workflow sees a card's files
// (the planner's delivery, the leak guard, the quota) through the tracker's app API.
package workflowfiles

import (
	"context"
	"errors"
	"io"
	"time"

	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Dir is the card files' directory below the data directory (inside the backup's artifacts tree, beside the plan
// chat's attachments, whose orphan sweep never sees it).
const Dir = "artifacts/card-attachments"

// Store is the card files' store over a workflow attachment file store rooted at Dir (one directory per card).
type Store struct{ Files workflowapp.AttachmentFiles }

var _ trackerapp.FileStore = Store{}

func (s Store) Open(issueID, id string) (io.ReadSeekCloser, error) { return s.Files.Open(issueID, id) }
func (s Store) Remove(issueID, name string) error                  { return s.Files.Remove(issueID, name) }
func (s Store) Walk(fn func(issueID, name string, mod time.Time) error) error {
	return s.Files.Walk(fn)
}

// Receiver is the workflow's file intake (workflowapp.Service).
type Receiver interface {
	ReceiveFile(ctx context.Context, userID, name string, body io.Reader, write workflowapp.FileWriter) (workflowapp.ReceivedFile, func(), error)
	AttachmentLimitsInUse() workflow.AttachmentLimits
}

// Intake receives card files through the workflow into Store.
type Intake struct {
	Workflow Receiver
	Store    Store
}

var _ trackerapp.FileIntake = Intake{}

// Limits are the plan chat's: a file as there, a card as a chat message, the same retention.
func (in Intake) Limits() tracker.AttachmentLimits {
	l := in.Workflow.AttachmentLimitsInUse()
	return tracker.AttachmentLimits{MaxFileBytes: l.MaxFileBytes, MaxCardBytes: l.MaxMessageBytes, MaxCardFiles: l.MaxFiles,
		TerminalGrace: l.TerminalGrace, FailedGrace: l.FailedTaskGrace(), MaxAge: l.MaxAge}
}

// Receive stores body as the card's file (issueID, id).
func (in Intake) Receive(ctx context.Context, userID, issueID, id, name string, body io.Reader) (trackerapp.StoredFile, func(), error) {
	f, release, err := in.Workflow.ReceiveFile(ctx, userID, name, body, func(r io.Reader, max int64) (int64, string, error) {
		return in.Store.Files.Write(ctx, issueID, id, r, max)
	})
	if err != nil {
		return trackerapp.StoredFile{}, nil, translate(err)
	}
	return trackerapp.StoredFile{Name: f.Name, ContentType: f.ContentType, Kind: string(f.Kind), Size: f.Size,
		SHA256: f.SHA256}, release, nil
}

// translate turns the workflow's attachment refusals into the tracker's (the same codes).
func translate(err error) error {
	var ae *workflow.AttachmentError
	switch {
	case errors.As(err, &ae):
		return &tracker.AttachmentError{Code: ae.Code, Limit: ae.Limit, Message: ae.Error()}
	case errors.Is(err, workflowapp.ErrAttachmentsUnavailable):
		return trackerapp.ErrAttachmentsUnavailable
	}
	return err
}

// Tracker is the tracker's view of card files (trackerapp.Service).
type Tracker interface {
	LiveFiles(ctx context.Context, issueID string) ([]tracker.Attachment, error)
	AllFiles(ctx context.Context, issueID string) ([]tracker.Attachment, error)
	OpenStoredFile(ctx context.Context, id string) (tracker.Attachment, io.ReadSeekCloser, error)
	StoredFileBytes(ctx context.Context) (int64, error)
}

// CardFiles is the workflow's CardFiles port over the tracker.
type CardFiles struct{ Tracker Tracker }

var _ workflowapp.CardFiles = CardFiles{}

func toWorkflow(f tracker.Attachment) workflow.Attachment {
	return workflow.Attachment{ID: f.ID, Name: f.Name, Size: f.Size, ContentType: f.ContentType,
		Kind: workflow.AttachmentKind(f.Kind), SHA256: f.SHA256, UploadedBy: f.UploadedBy, CreatedAt: f.CreatedAt}
}

// LiveCardFiles lists the card's stored files.
func (c CardFiles) LiveCardFiles(ctx context.Context, issueID string) ([]workflow.Attachment, error) {
	files, err := c.Tracker.LiveFiles(ctx, issueID)
	if err != nil {
		return nil, err
	}
	out := make([]workflow.Attachment, 0, len(files))
	for _, f := range files {
		out = append(out, toWorkflow(f))
	}
	return out, nil
}

// CardFileDigests are the digests of every file the card carried.
func (c CardFiles) CardFileDigests(ctx context.Context, issueID string) ([]workflowapp.FileDigest, error) {
	files, err := c.Tracker.AllFiles(ctx, issueID)
	if err != nil {
		return nil, err
	}
	out := make([]workflowapp.FileDigest, 0, len(files))
	for _, f := range files {
		out = append(out, workflowapp.FileDigest{SHA256: f.SHA256, Size: f.Size})
	}
	return out, nil
}

// OpenCardFile opens a stored card file (workflow.ErrNotFound when none).
func (c CardFiles) OpenCardFile(ctx context.Context, id string) (workflow.Attachment, io.ReadSeekCloser, error) {
	f, r, err := c.Tracker.OpenStoredFile(ctx, id)
	if errors.Is(err, tracker.ErrNotFound) {
		return workflow.Attachment{}, nil, workflow.ErrNotFound
	}
	if err != nil {
		return workflow.Attachment{}, nil, err
	}
	return toWorkflow(f), r, nil
}

// CardFileBytes is the size of the stored card files.
func (c CardFiles) CardFileBytes(ctx context.Context) (int64, error) {
	return c.Tracker.StoredFileBytes(ctx)
}
