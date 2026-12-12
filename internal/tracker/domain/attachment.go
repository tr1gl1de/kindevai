package domain

import (
	"errors"
	"fmt"
	"time"
)

// Card attachments (KIN-250, RFC KB KIN-A-34 §3.4): files on a card under the plan chat's limits and retention
// (KIN-123, KIN-229, KIN-256). The workflow context receives them (type sniffed from the bytes, per-file limit, the
// shared upload slots and quota); the tracker keeps the rows. A file's content is untrusted data: it never changes
// scope, tools or rights.

// Attachment is one file of a card.
type Attachment struct {
	ID          string
	IssueID     string
	UploadedBy  string // user id
	Name        string // a display name, never a path
	Size        int64
	ContentType string // sniffed
	Kind        string // image | video | text | document | archive
	SHA256      string // hex
	CreatedAt   time.Time
	// PurgedAt is when the file was removed (zero while stored) and PurgeReason why: the row stays so the card shows
	// the file was there, and its digest still guards the task's commits.
	PurgedAt    time.Time
	PurgeReason PurgeReason
}

// Purged reports that the attachment's file was removed.
func (a Attachment) Purged() bool { return !a.PurgedAt.IsZero() }

// PurgeReason says why a card file was removed.
type PurgeReason string

const (
	PurgeTaskFinished PurgeReason = "task_finished" // the card's task finished and the grace passed
	PurgeCardDone     PurgeReason = "card_done"     // the card sat in a done column without a running task
	PurgeExpired      PurgeReason = "expired"       // older than the maximum age
	PurgeDeleted      PurgeReason = "deleted"       // its uploader or a manager deleted it
)

// ErrAttachmentPurged: the file was removed; only its metadata is left (HTTP 410).
var ErrAttachmentPurged = errors.New("attachment file was removed")

// Attachment error codes: the plan chat's (the UI words them) and card_too_large.
const (
	AttachmentFileTooLarge  = "file_too_large"
	AttachmentCardTooLarge  = "card_too_large"
	AttachmentTooManyFiles  = "too_many_files"
	AttachmentUnsupported   = "unsupported_type"
	AttachmentEmpty         = "empty_file"
	AttachmentQuotaExceeded = "quota_exceeded"
	AttachmentUploadBusy    = "upload_busy"
)

// AttachmentError refuses a file; Limit is the limit reached (bytes or files) when there is one.
type AttachmentError struct {
	Code    string
	Limit   int64
	Message string // the receiving context's wording, if any
}

func (e *AttachmentError) Error() string {
	switch {
	case e.Code == AttachmentCardTooLarge:
		return fmt.Sprintf("the card's files are larger than %d bytes", e.Limit)
	case e.Code == AttachmentTooManyFiles:
		return fmt.Sprintf("a card carries at most %d files", e.Limit)
	case e.Message != "":
		return e.Message
	}
	return e.Code
}

// AttachmentLimits bound a card's files: one file and the quota as for the plan chat, a card as a chat message
// (its files and their total size); retention as the plan chat's.
type AttachmentLimits struct {
	MaxFileBytes  int64
	MaxCardBytes  int64
	MaxCardFiles  int
	TerminalGrace time.Duration
	FailedGrace   time.Duration // 0: TerminalGrace
	MaxAge        time.Duration // 0: off
}

// CheckCard refuses one more file of size on a card that stores live files (purged ones do not count).
func (l AttachmentLimits) CheckCard(live []Attachment, size int64) error {
	n, total := 0, size
	for _, a := range live {
		if !a.Purged() {
			n++
			total += a.Size
		}
	}
	switch {
	case n+1 > l.MaxCardFiles:
		return &AttachmentError{Code: AttachmentTooManyFiles, Limit: int64(l.MaxCardFiles)}
	case total > l.MaxCardBytes:
		return &AttachmentError{Code: AttachmentCardTooLarge, Limit: l.MaxCardBytes}
	}
	return nil
}

// CardRetention is what retention needs of a card that stores files.
type CardRetention struct {
	Done          bool      // the card is in a done column
	DoneSince     time.Time // since when (its last move)
	TaskState     string    // its workflow task's state; "" without a task
	TaskUpdatedAt time.Time // when the task last changed state
}

// Workflow task states retention tells apart.
const (
	taskCompleted = "COMPLETED"
	taskFailed    = "FAILED"
)

// PurgeCutoff says whether a card's files are due for removal at now: its task COMPLETED or CANCELLED for the
// terminal grace, or FAILED for the failed grace (it may be retried); a card in a done column without a running task
// for the terminal grace. Files stored at or before cutoff go (a file added later keeps its own grace).
func (l AttachmentLimits) PurgeCutoff(r CardRetention, now time.Time) (cutoff time.Time, reason PurgeReason, ok bool) {
	failedGrace := l.FailedGrace
	if failedGrace <= 0 {
		failedGrace = l.TerminalGrace
	}
	due := func(since time.Time, grace time.Duration, why PurgeReason) (time.Time, PurgeReason, bool) {
		if since.IsZero() || now.Sub(since) < grace {
			return time.Time{}, "", false
		}
		return now.Add(-grace), why, true
	}
	switch r.TaskState {
	case taskCompleted, taskCancelled:
		return due(r.TaskUpdatedAt, l.TerminalGrace, PurgeTaskFinished)
	case taskFailed:
		if c, why, ok := due(r.TaskUpdatedAt, failedGrace, PurgeTaskFinished); ok {
			return c, why, ok
		}
		if r.Done {
			return due(later(r.DoneSince, r.TaskUpdatedAt), l.TerminalGrace, PurgeCardDone)
		}
		return time.Time{}, "", false
	case "":
		if r.Done {
			return due(r.DoneSince, l.TerminalGrace, PurgeCardDone)
		}
	}
	return time.Time{}, "", false
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
