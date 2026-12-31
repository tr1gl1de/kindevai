package app

import (
	"context"
	"errors"
	"io"
	"slices"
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
	// TaskFiles are the files of the task itself, removed ones too, oldest first (KIN-368).
	TaskFiles(ctx context.Context, taskID string) ([]domain.Attachment, error)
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
	// Retention (KIN-229): tasks in one of states unchanged since before with sent files still stored; sent files
	// stored since before; marking files removed (only those not yet: it reports how many it marked). Files held at now
	// (Attachment.KeepUntil, KIN-297) are left out of the first two.
	FinishedTasksWithFiles(ctx context.Context, states []domain.TaskState, before, now time.Time, limit int) ([]string, error)
	ExpiredAttachments(ctx context.Context, before, now time.Time, limit int) ([]domain.Attachment, error)
	// KeptAttachments sums the files held at now in the projects (nil: all), with at most limit of their tasks.
	KeptAttachments(ctx context.Context, projectIDs []string, now time.Time, limit int) (KeptAttachments, error)
	PurgeAttachments(ctx context.Context, ids []string, reason domain.PurgeReason, at time.Time) (int, error)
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
	// KindDiscussionAttachmentsPurged: the sweep removed a task's files (KIN-229): its task finished or they passed
	// the maximum age. KindDiscussionAttachmentDeleted: a manager deleted a sent file.
	KindDiscussionAttachmentsPurged = "plan_discussion.attachments_purged"
	KindDiscussionAttachmentDeleted = "plan_discussion.attachment_deleted"
	// The files of the task itself (KIN-368).
	KindTaskFileAdded   = "workflow.task_file_added"
	KindTaskFileDeleted = "workflow.task_file_deleted"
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
	used, err := s.storedBytes(ctx)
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

	a := domain.Attachment{ID: s.NewID(), TaskID: t.ID, UploadedBy: p.UserID, CreatedAt: s.now()}
	f, err := receive(name, body, lim, func(r io.Reader, max int64) (int64, string, error) {
		return s.AttachmentFiles.Write(ctx, t.ID, a.ID, r, max)
	})
	if err != nil {
		return domain.Attachment{}, err
	}
	a.Name, a.ContentType, a.Kind, a.Size, a.SHA256 = f.Name, f.ContentType, f.Kind, f.Size, f.SHA256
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

// RemoveAttachment deletes p's draft attachment before it is sent. A sent one is deleted by a manager of the task's
// project (KIN-229: a secret sent by mistake): its file goes, its row stays marked deleted; deleting it again changes
// nothing.
func (s *Service) RemoveAttachment(ctx context.Context, p auth.Principal, taskID, id string) error {
	if err := s.attachmentsOn(); err != nil {
		return err
	}
	var a domain.Attachment
	removed := false
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		removed = false
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		manage := s.mayManage(ctx, p, t.ProjectID)
		if manage != nil && !errors.Is(manage, ErrForbidden) {
			return manage
		}
		if a, err = s.Attachments.Attachment(ctx, id); err != nil {
			return err
		}
		// A member: their own drafts, and their own files of a task that was not planned yet.
		if manage != nil && (a.TaskID != t.ID || a.UploadedBy != p.UserID || !a.Draft() && (!a.TaskFile || t.State != domain.TaskCreated)) {
			return manage
		}
		switch {
		case a.TaskID != t.ID || a.Draft() && a.UploadedBy != p.UserID:
			return domain.ErrNotFound
		case a.Purged():
			return nil
		case !a.Draft():
			kind := KindDiscussionAttachmentDeleted
			if a.TaskFile {
				kind = KindTaskFileDeleted
			}
			n, err := s.Attachments.PurgeAttachments(ctx, []string{a.ID}, domain.PurgeDeleted, s.now())
			if err != nil || n == 0 {
				return err
			}
			removed = true
			return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind,
				ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"attachment": a.ID, "name": a.Name,
					"size": strconv.FormatInt(a.Size, 10), "sha256": a.SHA256}})
		}
		if err := s.Attachments.DeleteAttachment(ctx, id); err != nil {
			return err
		}
		removed = true
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionAttachmentRemoved,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"attachment": a.ID, "name": a.Name}})
	})
	if err != nil || !removed {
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
	if a.TaskID != t.ID || a.Draft() && a.UploadedBy != p.UserID {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	if a.Purged() {
		return domain.Attachment{}, nil, domain.ErrAttachmentPurged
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
		if errors.Is(err, domain.ErrNotFound) || err == nil && (a.TaskID != t.ID || a.UploadedBy != p.UserID || !a.Draft()) {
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

// SweepAttachments removes the files of tasks that finished more than TerminalGrace ago (FAILED ones: the failed
// grace, KIN-256) and sent files older than MaxAge (KIN-229: their rows stay, marked purged), drafts older than DraftTTL and stored files without a row (their
// task or message was deleted, or an upload never committed) or of a purged row, older than an hour. It returns how
// many files it removed.
func (s *Service) SweepAttachments(ctx context.Context) (int, error) {
	if err := s.attachmentsOn(); err != nil {
		return 0, err
	}
	now := s.now()
	removed, failed, err := s.purgeRetained(ctx, now)
	if err != nil {
		return removed, err
	}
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
	err = s.AttachmentFiles.Walk(func(task, name string, mod time.Time) error {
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

// MessageAttachments returns the attachments a message carries whose files are still stored (none when attachments
// are off).
func (s *Service) MessageAttachments(ctx context.Context, messageID string) ([]domain.Attachment, error) {
	if s.attachmentsOn() != nil {
		return nil, nil
	}
	list, err := s.Attachments.AttachmentsOf(ctx, messageID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, domain.Attachment.Purged), nil
}

// CurrentAttempt reports whether runner still holds the attempt (step, fence) of a planning run or of a plan step
// (KIN-368), reading only: the attachment download endpoint asks it per request and must not queue on the database's
// single writer.
func (s *Service) CurrentAttempt(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.CheckArtifactAttempt(ctx, ArtifactAttempt{Runner: runnerID, Step: stepID, Fence: fence})
}

// RunnerAttachment opens a sent attachment for delivery to a runner (KIN-124; the caller checked the runner's token
// and attempt).
func (s *Service) RunnerAttachment(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, nil, err
	}
	a, err := s.Attachments.Attachment(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return s.otherFile(ctx, id)
	}
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if a.Draft() || a.Purged() {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	f, err := s.AttachmentFiles.Open(a.TaskID, a.ID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return a, f, nil
}

// otherFile opens a file a runner is given that is not the plan chat's: a card's, given to its task's planner (KIN-250),
// or a chat message's, given to the orchestrator's run that answers it.
func (s *Service) otherFile(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if s.CardFiles != nil {
		if a, f, err := s.CardFiles.OpenCardFile(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			return a, f, err
		}
	}
	if s.ChatFiles != nil {
		return s.ChatFiles.OpenChatFile(ctx, id)
	}
	return domain.Attachment{}, nil, domain.ErrNotFound
}

// purgeRetained removes the files retention no longer keeps (KIN-229): every sent file of a task that has been
// COMPLETED or CANCELLED for TerminalGrace or FAILED for the failed grace (KIN-256: it may be retried; a retry leaves
// FAILED, which cancels the purge, and failing again starts the grace over), then (with MaxAge) sent files older
// than MaxAge. A file held from before these rules (KeepUntil, KIN-297) waits for its date. Each task's purge is one
// audited transaction; the files are removed after it (one left behind goes with the orphan sweep).
func (s *Service) purgeRetained(ctx context.Context, now time.Time) (int, []error, error) {
	lim := s.attachmentLimits()
	removed := 0
	var failed []error
	progress := 0 // files marked in the current batch: a batch that marks none ends its loop (no spinning)
	purge := func(taskID string, reason domain.PurgeReason, pick func(domain.Attachment) bool, check func(domain.Task) bool) error {
		files, err := s.purgeTask(ctx, taskID, reason, now, pick, check)
		if err != nil {
			return err
		}
		progress += len(files)
		for _, a := range files {
			if err := s.AttachmentFiles.Remove(a.TaskID, a.ID); err != nil {
				failed = append(failed, err)
				continue
			}
			removed++
		}
		return nil
	}
	for _, g := range lim.FinishedGraces() {
		finishedBefore := now.Add(-g.Grace)
		for {
			progress = 0
			tasks, err := s.Attachments.FinishedTasksWithFiles(ctx, g.States, finishedBefore, now, sweepBatch)
			if err != nil {
				return removed, failed, err
			}
			for _, id := range tasks {
				if err := purge(id, domain.PurgeTaskFinished, func(domain.Attachment) bool { return true }, func(t domain.Task) bool {
					return slices.Contains(g.States, t.State) && t.UpdatedAt.Before(finishedBefore) // not retried meanwhile
				}); err != nil {
					return removed, failed, err
				}
			}
			if len(tasks) < sweepBatch || progress == 0 {
				break
			}
		}
	}
	if lim.MaxAge <= 0 {
		return removed, failed, nil
	}
	before := now.Add(-lim.MaxAge)
	for {
		progress = 0
		old, err := s.Attachments.ExpiredAttachments(ctx, before, now, sweepBatch)
		if err != nil {
			return removed, failed, err
		}
		seen := map[string]bool{}
		for _, a := range old {
			if seen[a.TaskID] {
				continue
			}
			seen[a.TaskID] = true
			if err := purge(a.TaskID, domain.PurgeExpired, func(a domain.Attachment) bool { return a.CreatedAt.Before(before) },
				func(domain.Task) bool { return true }); err != nil {
				return removed, failed, err
			}
		}
		if len(old) < sweepBatch || progress == 0 {
			break
		}
	}
	return removed, failed, nil
}

// purgeTask marks the task's sent files pick selects as purged for reason and records it once (the system acts),
// when check still holds for the task; it returns the attachments it purged.
func (s *Service) purgeTask(ctx context.Context, taskID string, reason domain.PurgeReason, now time.Time,
	pick func(domain.Attachment) bool, check func(domain.Task) bool) ([]domain.Attachment, error) {
	var out []domain.Attachment
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		out = nil
		t, err := s.Repo.Task(ctx, taskID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil // went with its project: the rows cascade, the orphan sweep removes the files
		}
		if err != nil || !check(t) {
			return err
		}
		byMessage, err := s.Attachments.MessageAttachments(ctx, t.ID)
		if err != nil {
			return err
		}
		own, err := s.Attachments.TaskFiles(ctx, t.ID)
		if err != nil {
			return err
		}
		byMessage[""] = own // the files of the task itself (KIN-368) follow the same rules
		var ids, names []string
		var size int64
		for _, list := range byMessage {
			for _, a := range list {
				if !a.Purged() && !a.KeepUntil.After(now) && pick(a) {
					out, ids, names, size = append(out, a), append(ids, a.ID), append(names, a.Name), size+a.Size
				}
			}
		}
		if len(ids) == 0 {
			return nil
		}
		if _, err := s.Attachments.PurgeAttachments(ctx, ids, reason, now); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDiscussionAttachmentsPurged,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"reason": string(reason),
				"count": strconv.Itoa(len(ids)), "size": strconv.FormatInt(size, 10), "attachments": strings.Join(ids, ","),
				"names": truncateUTF8(strings.Join(names, ", "), 1000)}})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// KeptAttachments are the files from before the retention rules that an upgrade keeps for a while (KIN-297).
type KeptAttachments struct {
	Files int
	Bytes int64
	Until time.Time // when the first of them falls under the rules; zero without files
	Tasks []KeptTask
}

// KeptTask is a task with such files.
type KeptTask struct {
	ID, Title string
	Files     int
}

// maxKeptTasks bounds the tasks the notice names.
const maxKeptTasks = 20

// KeptAttachmentsAs sums the held files of the projects p manages, so they can be saved before the rules remove them.
func (s *Service) KeptAttachmentsAs(ctx context.Context, p auth.Principal) (KeptAttachments, error) {
	if s.Attachments == nil {
		return KeptAttachments{}, nil
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return KeptAttachments{}, err
	}
	projects := []string{}
	for id, role := range v {
		if p.Owner || role == RoleOwner || role == RoleProjectAdmin {
			projects = append(projects, id)
		}
	}
	return s.Attachments.KeptAttachments(ctx, projects, s.now(), maxKeptTasks)
}

// KeptAttachments sums the held files of the installation (the log line at start).
func (s *Service) KeptAttachments(ctx context.Context) (KeptAttachments, error) {
	if s.Attachments == nil {
		return KeptAttachments{}, nil
	}
	return s.Attachments.KeptAttachments(ctx, nil, s.now(), 1)
}
