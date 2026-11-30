package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Plan chat attachments (KIN-123, KB KIN-A-15). A writer of the discussion uploads a file (streamed to the
// attachment store, typed by its bytes, bounded per file, per message and by the installation's quota): it is their
// draft until they send it with a message. Readers of the discussion download sent attachments; a draft is its
// uploader's only. Drafts never sent expire (SweepAttachments), and files go with their task.

// AttachmentRepository stores attachment rows on the caller's transaction.
type AttachmentRepository interface {
	CreateAttachment(ctx context.Context, a *domain.Attachment) error
	Attachment(ctx context.Context, id string) (domain.Attachment, error) // domain.ErrNotFound
	DraftAttachments(ctx context.Context, taskID, userID string) ([]domain.Attachment, error)
	// MessageAttachments returns the task's sent attachments by message id.
	MessageAttachments(ctx context.Context, taskID string) (map[string][]domain.Attachment, error)
	AttachmentsOf(ctx context.Context, messageID string) ([]domain.Attachment, error)
	// BindAttachments binds drafts to a message; domain.ErrConflict when one is no longer a draft.
	BindAttachments(ctx context.Context, ids []string, messageID string) error
	DeleteAttachment(ctx context.Context, id string) error
	// DeleteDraft deletes the attachment only while it is a draft and reports whether it did.
	DeleteDraft(ctx context.Context, id string) (bool, error)
	// UserDraftBytes is the size of the user's drafts over all tasks.
	UserDraftBytes(ctx context.Context, userID string) (int64, error)
	StaleDrafts(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error)
	AttachmentBytes(ctx context.Context) (int64, error)
	AttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error)
}

// AttachmentReader reads a stored attachment.
type AttachmentReader interface {
	io.ReadSeekCloser
}

// AttachmentFiles stores the attachments' bytes.
type AttachmentFiles interface {
	// Write streams r into the new file (taskID, id), at most max bytes (ErrFileTooLarge beyond: nothing is kept),
	// and returns its size and hex SHA-256.
	Write(ctx context.Context, taskID, id string, r io.Reader, max int64) (int64, string, error)
	Open(taskID, id string) (AttachmentReader, error)
	// Remove deletes a stored file or part file (missing: no error).
	Remove(taskID, name string) error
	// Walk visits every stored file and part file.
	Walk(fn func(taskID, name string, mod time.Time) error) error
}

// ErrFileTooLarge: the upload went beyond the per-file limit.
var ErrFileTooLarge = errors.New("attachment over the size limit")

// ErrAttachmentsUnavailable: attachments are not configured in this process.
var ErrAttachmentsUnavailable = errors.New("workflow: plan chat attachments not configured")

// Audit event kinds of attachments.
const (
	KindDiscussionAttachmentUploaded = "plan_discussion.attachment_uploaded"
	KindDiscussionAttachmentRemoved  = "plan_discussion.attachment_removed"
)

// Attachment housekeeping.
const (
	// MaxConcurrentUploads bounds the uploads the Control Plane receives at once (disk and CPU of a small box), and
	// MaxUserUploads those of one user, so one user cannot hold every slot.
	MaxConcurrentUploads = 4
	MaxUserUploads       = 2
	// UserDraftMessages bounds a user's drafts over all tasks to this many messages' worth of bytes, so one user
	// cannot fill the installation's quota with drafts.
	UserDraftMessages = 2
	// DraftTTL is how long an attachment that was never sent is kept.
	DraftTTL = 24 * time.Hour
	// orphanGrace keeps a file without a row (an upload being committed, a part file being written) this long.
	orphanGrace = time.Hour
	sweepBatch  = 500
)

func (s *Service) attachmentsOn() error {
	if err := s.discussionOn(); err != nil {
		return err
	}
	if s.Attachments == nil || s.AttachmentFiles == nil || s.Uploads == nil {
		return ErrAttachmentsUnavailable
	}
	return nil
}

func (s *Service) attachmentLimits() domain.AttachmentLimits {
	if s.AttachmentLimits == (domain.AttachmentLimits{}) {
		return domain.DefaultAttachmentLimits()
	}
	return s.AttachmentLimits
}

// AttachmentLimitsInUse are the attachment limits this process applies.
func (s *Service) AttachmentLimitsInUse() domain.AttachmentLimits { return s.attachmentLimits() }

// UploadGate bounds the uploads in progress (MaxConcurrentUploads) and keeps room in the quota for each of them
// (a whole file), so concurrent uploads cannot overrun it.
type UploadGate struct {
	mu       sync.Mutex
	uploads  int
	reserved int64
	byUser   map[string]int
}

// NewUploadGate returns an idle gate.
func NewUploadGate() *UploadGate { return &UploadGate{byUser: map[string]int{}} }

// reserveUpload takes one of the concurrent upload slots and room for a whole file in the quota; release frees both.
func (s *Service) reserveUpload(ctx context.Context, userID string, lim domain.AttachmentLimits) (release func(), err error) {
	g := s.Uploads
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.uploads >= MaxConcurrentUploads || g.byUser[userID] >= MaxUserUploads {
		return nil, &domain.AttachmentError{Code: domain.AttachmentUploadBusy}
	}
	used, err := s.Attachments.AttachmentBytes(ctx)
	if err != nil {
		return nil, err
	}
	if lim.Quota == 0 || used+g.reserved+lim.MaxFileBytes > lim.Quota {
		return nil, &domain.AttachmentError{Code: domain.AttachmentQuotaExceeded, Limit: lim.Quota}
	}
	g.uploads++
	g.byUser[userID]++
	g.reserved += lim.MaxFileBytes
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.uploads--
		if g.byUser[userID]--; g.byUser[userID] <= 0 {
			delete(g.byUser, userID)
		}
		g.reserved -= lim.MaxFileBytes
	}, nil
}

// checkUserDrafts refuses a further draft of size when the user's drafts over all tasks would pass
// UserDraftMessages messages' worth.
func (s *Service) checkUserDrafts(ctx context.Context, userID string, size int64, lim domain.AttachmentLimits) error {
	used, err := s.Attachments.UserDraftBytes(ctx, userID)
	if err != nil {
		return err
	}
	if limit := UserDraftMessages * lim.MaxMessageBytes; used+size > limit {
		return &domain.AttachmentError{Code: domain.AttachmentDraftsTooLarge, Limit: limit}
	}
	return nil
}

// UploadAttachment stores body as a draft attachment of p for the task's next message. Only writers of the
// discussion upload (ErrForbidden; domain.ErrNotFound for a task p does not see) while the plan may change; the
// type is sniffed from the bytes (name only refines containers), the limits refuse with *domain.AttachmentError.
func (s *Service) UploadAttachment(ctx context.Context, p auth.Principal, taskID, name string, body io.Reader) (domain.Attachment, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, err
	}
	lim := s.attachmentLimits()
	t, _, err := s.discussionTask(ctx, p, taskID)
	if err != nil {
		return domain.Attachment{}, err
	}
	drafts, err := s.Attachments.DraftAttachments(ctx, t.ID, p.UserID)
	if err != nil {
		return domain.Attachment{}, err
	}
	if err := lim.CheckDraft(drafts, 1); err != nil {
		return domain.Attachment{}, err
	}
	if err := s.checkUserDrafts(ctx, p.UserID, 1, lim); err != nil {
		return domain.Attachment{}, err
	}
	release, err := s.reserveUpload(ctx, p.UserID, lim)
	if err != nil {
		return domain.Attachment{}, err
	}
	defer release()

	name = domain.AttachmentName(name)
	head := make([]byte, domain.SniffBytes)
	n, err := io.ReadFull(body, head)
	complete := errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
	if err != nil && !complete {
		return domain.Attachment{}, fmt.Errorf("receiving the attachment: %w", err)
	}
	head = head[:n]
	ct, kind, err := domain.SniffAttachment(name, head, complete)
	if err != nil {
		return domain.Attachment{}, err
	}
	a := domain.Attachment{ID: s.NewID(), TaskID: t.ID, UploadedBy: p.UserID, Name: name, ContentType: ct, Kind: kind,
		CreatedAt: s.now()}
	size, sum, err := s.AttachmentFiles.Write(ctx, t.ID, a.ID, io.MultiReader(bytes.NewReader(head), body), lim.MaxFileBytes)
	if errors.Is(err, ErrFileTooLarge) {
		return domain.Attachment{}, &domain.AttachmentError{Code: domain.AttachmentFileTooLarge, Limit: lim.MaxFileBytes}
	}
	if err != nil {
		return domain.Attachment{}, err
	}
	a.Size, a.SHA256 = size, sum
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, _, err := s.discussionTask(ctx, p, taskID)
		if err != nil {
			return err
		}
		drafts, err := s.Attachments.DraftAttachments(ctx, t.ID, p.UserID)
		if err != nil {
			return err
		}
		if err := lim.CheckDraft(drafts, a.Size); err != nil {
			return err
		}
		if err := s.checkUserDrafts(ctx, p.UserID, a.Size, lim); err != nil {
			return err
		}
		if err := s.Attachments.CreateAttachment(ctx, &a); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionAttachmentUploaded,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"attachment": a.ID, "name": a.Name,
				"size": strconv.FormatInt(a.Size, 10), "contentType": a.ContentType, "sha256": a.SHA256}})
	})
	if err != nil {
		_ = s.AttachmentFiles.Remove(t.ID, a.ID)
		return domain.Attachment{}, err
	}
	return a, nil
}

// RemoveAttachment deletes p's draft attachment before it is sent (a sent one stays with its message: 409).
func (s *Service) RemoveAttachment(ctx context.Context, p auth.Principal, taskID, id string) error {
	if err := s.attachmentsOn(); err != nil {
		return err
	}
	var a domain.Attachment
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		if err := s.mayManage(ctx, p, t.ProjectID); err != nil {
			return err
		}
		if a, err = s.Attachments.Attachment(ctx, id); err != nil {
			return err
		}
		if a.TaskID != t.ID || a.UploadedBy != p.UserID {
			return domain.ErrNotFound
		}
		if a.MessageID != "" {
			return fmt.Errorf("attachment %s was sent: %w", id, domain.ErrInvalidTransition)
		}
		if err := s.Attachments.DeleteAttachment(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionAttachmentRemoved,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"attachment": a.ID, "name": a.Name}})
	})
	if err != nil {
		return err
	}
	_ = s.AttachmentFiles.Remove(a.TaskID, a.ID) // best effort: the orphan sweep removes a file left behind
	return nil
}

// OpenAttachment opens an attachment for a reader of the task's discussion: sent attachments to anyone who sees
// the task, a draft to its uploader only (domain.ErrNotFound otherwise).
func (s *Service) OpenAttachment(ctx context.Context, p auth.Principal, taskID, id string) (domain.Attachment, AttachmentReader, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, nil, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	a, err := s.Attachments.Attachment(ctx, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if a.TaskID != t.ID || a.MessageID == "" && a.UploadedBy != p.UserID {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	f, err := s.AttachmentFiles.Open(a.TaskID, a.ID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return a, f, nil
}

// draftsToSend checks the drafts ids of p for task t and the message limits (in the caller's transaction).
func (s *Service) draftsToSend(ctx context.Context, p auth.Principal, t domain.Task, ids []string) ([]domain.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if s.Attachments == nil {
		return nil, ErrAttachmentsUnavailable
	}
	seen := map[string]bool{}
	var out []domain.Attachment
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		a, err := s.Attachments.Attachment(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || err == nil && (a.TaskID != t.ID || a.UploadedBy != p.UserID || a.MessageID != "") {
			return nil, &domain.ValidationError{Field: "attachments", Code: "unknown_attachment"}
		}
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := s.attachmentLimits().CheckMessage(out); err != nil {
		return nil, err
	}
	return out, nil
}

// SweepAttachments removes drafts older than DraftTTL and stored files without a row (their task or message was
// deleted, or an upload never committed) older than an hour. It returns how many files it removed.
func (s *Service) SweepAttachments(ctx context.Context) (int, error) {
	if err := s.attachmentsOn(); err != nil {
		return 0, err
	}
	now := s.now()
	removed := 0
	var failed []error
	for {
		stale, err := s.Attachments.StaleDrafts(ctx, now.Add(-DraftTTL), sweepBatch)
		if err != nil {
			return removed, err
		}
		for _, a := range stale {
			// Only while still a draft: one sent meanwhile stays with its message.
			deleted, err := s.Attachments.DeleteDraft(ctx, a.ID)
			if err != nil {
				return removed, err
			}
			if !deleted {
				continue
			}
			if err := s.AttachmentFiles.Remove(a.TaskID, a.ID); err != nil {
				failed = append(failed, err) // the file is an orphan now: the walk retries it
				continue
			}
			removed++
		}
		if len(stale) < sweepBatch {
			break
		}
	}
	type file struct{ task, name string }
	var batch []file
	flush := func() error {
		ids := make([]string, 0, len(batch))
		for _, f := range batch {
			ids = append(ids, f.name)
		}
		known, err := s.Attachments.AttachmentIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, f := range batch {
			if known[f.name] && !strings.HasSuffix(f.name, ".part") {
				continue
			}
			if err := s.AttachmentFiles.Remove(f.task, f.name); err != nil {
				failed = append(failed, err)
				continue
			}
			removed++
		}
		batch = batch[:0]
		return nil
	}
	err := s.AttachmentFiles.Walk(func(task, name string, mod time.Time) error {
		if now.Sub(mod) < orphanGrace {
			return nil
		}
		if batch = append(batch, file{task, name}); len(batch) >= sweepBatch {
			return flush()
		}
		return nil
	})
	if err == nil && len(batch) > 0 {
		err = flush()
	}
	if err != nil {
		return removed, err
	}
	return removed, errors.Join(failed...)
}

// MessageAttachments returns the attachments a message carries (none when attachments are off).
func (s *Service) MessageAttachments(ctx context.Context, messageID string) ([]domain.Attachment, error) {
	if s.attachmentsOn() != nil {
		return nil, nil
	}
	return s.Attachments.AttachmentsOf(ctx, messageID)
}

// CurrentPlanningAttempt reports whether runner still holds the planning attempt (step, fence), reading only: the
// attachment download endpoint asks it per request and must not queue on the database's single writer.
func (s *Service) CurrentPlanningAttempt(ctx context.Context, stepID, runnerID string, fence int64) error {
	id, ok := domain.PlanningRunID(stepID)
	if !ok || s.Planning == nil {
		return domain.ErrNotFound
	}
	run, err := s.Planning.PlanningRun(ctx, id)
	if err != nil {
		return err
	}
	return run.Check(runnerID, fence)
}

// RunnerAttachment opens a sent attachment for delivery to a runner (KIN-124; the caller checked the runner's token
// and attempt).
func (s *Service) RunnerAttachment(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, nil, err
	}
	a, err := s.Attachments.Attachment(ctx, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if a.MessageID == "" {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	f, err := s.AttachmentFiles.Open(a.TaskID, a.ID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return a, f, nil
}
