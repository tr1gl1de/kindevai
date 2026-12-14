package domain

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Plan chat attachments (KIN-123, KB KIN-A-15 "Вложения в обсуждении плана"): files a user sends with a discussion
// message. An attachment is uploaded first (a draft of its uploader, MessageID empty), then bound to the message it
// is sent with. Its type is decided from its bytes (SniffAttachment), never from what the client claims; its content
// is untrusted data that never changes scope, tools or rights.

// AttachmentKind is what an attachment is to the planner's CLI.
type AttachmentKind string

const (
	AttachmentImage    AttachmentKind = "image"    // png, jpeg, gif, webp: shown to the CLI as an image
	AttachmentVideo    AttachmentKind = "video"    // mp4, quicktime, webm
	AttachmentText     AttachmentKind = "text"     // valid UTF-8 without NUL: code, logs, notes
	AttachmentDocument AttachmentKind = "document" // pdf, office documents
	AttachmentArchive  AttachmentKind = "archive"  // zip, tar, tar.gz: unpacked on the runner only (KIN-124)
)

// Attachment is one stored file of a plan discussion.
type Attachment struct {
	ID        string
	TaskID    string
	MessageID string // "" while a draft, and for a file of the task itself
	// TaskFile: added to the task with its description (KIN-368), not sent with a chat message.
	TaskFile    bool
	UploadedBy  string
	Name        string // AttachmentName: a display name, never a path
	Size        int64
	ContentType string // sniffed
	Kind        AttachmentKind
	SHA256      string // hex
	CreatedAt   time.Time
	// PurgedAt is when the file was removed (KIN-229; zero while it is stored) and PurgeReason why: the row stays so
	// the chat shows the file was there, and its digest still guards the task's commits.
	PurgedAt    time.Time
	PurgeReason PurgeReason
	// KeepUntil holds a file from before the retention rules (KIN-297): they do not remove it earlier. Zero: no hold.
	KeepUntil time.Time
}

// Draft reports a file uploaded for a chat message that was not sent yet.
func (a Attachment) Draft() bool { return a.MessageID == "" && !a.TaskFile }

// Purged reports that the attachment's file was removed.
func (a Attachment) Purged() bool { return !a.PurgedAt.IsZero() }

// PurgeReason says why an attachment's file was removed (KIN-229).
type PurgeReason string

const (
	PurgeTaskFinished PurgeReason = "task_finished" // the task reached a terminal state and the grace period passed
	PurgeExpired      PurgeReason = "expired"       // older than the maximum age while the task went on
	PurgeDeleted      PurgeReason = "deleted"       // a manager deleted it (e.g. a secret sent by mistake)
)

// ErrAttachmentPurged: the attachment's file was removed; only its metadata is left.
var ErrAttachmentPurged = errors.New("attachment file was removed")

// Attachment error codes (the UI words them in its language).
const (
	AttachmentFileTooLarge    = "file_too_large"
	AttachmentMessageTooLarge = "message_too_large"
	AttachmentTooManyFiles    = "too_many_files"
	AttachmentUnsupported     = "unsupported_type"
	AttachmentEmpty           = "empty_file"
	AttachmentQuotaExceeded   = "quota_exceeded"
	AttachmentUploadBusy      = "upload_busy"
	AttachmentDraftsTooLarge  = "drafts_too_large"
)

// AttachmentError refuses an attachment; Limit is the limit reached (bytes or files) when there is one.
type AttachmentError struct {
	Code  string
	Limit int64
}

func (e *AttachmentError) Error() string {
	switch e.Code {
	case AttachmentFileTooLarge:
		return fmt.Sprintf("the file is larger than %d bytes", e.Limit)
	case AttachmentMessageTooLarge:
		return fmt.Sprintf("the message's attachments are larger than %d bytes", e.Limit)
	case AttachmentTooManyFiles:
		return fmt.Sprintf("a message carries at most %d files", e.Limit)
	case AttachmentUnsupported:
		return "this file type is not accepted (images, video, text, pdf/office documents and zip/tar archives are)"
	case AttachmentEmpty:
		return "the file is empty"
	case AttachmentQuotaExceeded:
		return "the attachment storage is full"
	case AttachmentDraftsTooLarge:
		return fmt.Sprintf("your unsent attachments over all tasks are larger than %d bytes; send or remove some", e.Limit)
	case AttachmentUploadBusy:
		return "too many uploads at once; try again shortly"
	}
	return e.Code
}

// AttachmentLimits bound the plan chat's attachments.
type AttachmentLimits struct {
	MaxFileBytes    int64 // one file (video included)
	MaxMessageBytes int64 // all files of one message
	MaxFiles        int   // files of one message
	Quota           int64 // all stored attachments of the installation; 0 turns uploads off
	// Retention (KIN-229): files are needed only while their task is worked on. TerminalGrace is how long they stay
	// after the task reached a terminal state (0: removed by the next sweep); MaxAge removes sent files of a task
	// still open once they are older (0: off). A FAILED task may be retried (KIN-256), so its files stay FailedGrace
	// instead (0: TerminalGrace).
	TerminalGrace time.Duration
	FailedGrace   time.Duration
	MaxAge        time.Duration
}

// FailedTaskGrace is how long a FAILED task's files stay: FailedGrace, or TerminalGrace when it is 0 (KIN-256).
func (l AttachmentLimits) FailedTaskGrace() time.Duration {
	if l.FailedGrace > 0 {
		return l.FailedGrace
	}
	return l.TerminalGrace
}

// FinishedGrace is how long what a task in one of States leaves behind is kept.
type FinishedGrace struct {
	States []TaskState
	Grace  time.Duration
}

// FinishedGraces are the retention periods of finished tasks: the files (KIN-229) and the runners' CLI sessions
// (KIN-239) follow the same ones. A FAILED task may be retried, so it has its own.
func (l AttachmentLimits) FinishedGraces() []FinishedGrace {
	return []FinishedGrace{{[]TaskState{TaskCompleted, TaskCancelled}, l.TerminalGrace},
		{[]TaskState{TaskFailed}, l.FailedTaskGrace()}}
}

// DefaultAttachmentLimits fit the 1 vCPU / 1 GB Control Plane: 20 MiB per file, 50 MiB and 10 files per message,
// 2 GiB in all; files go 1 h after their task finished (7 days after it failed: it may be retried), or after 30 days.
func DefaultAttachmentLimits() AttachmentLimits {
	return AttachmentLimits{MaxFileBytes: 20 << 20, MaxMessageBytes: 50 << 20, MaxFiles: 10, Quota: 2 << 30,
		TerminalGrace: time.Hour, FailedGrace: 7 * 24 * time.Hour, MaxAge: 30 * 24 * time.Hour}
}

// Validate checks the limits' consistency.
func (l AttachmentLimits) Validate() error {
	switch {
	case l.MaxFileBytes < 1:
		return invalid("maxFileBytes", "out_of_range")
	case l.MaxMessageBytes < l.MaxFileBytes:
		return invalid("maxMessageBytes", "out_of_range")
	case l.MaxFiles < 1:
		return invalid("maxFiles", "out_of_range")
	case l.Quota < 0:
		return invalid("quota", "out_of_range")
	case l.TerminalGrace < 0:
		return invalid("terminalGrace", "out_of_range")
	case l.FailedGrace < 0:
		return invalid("failedGrace", "out_of_range")
	case l.MaxAge < 0:
		return invalid("maxAge", "out_of_range")
	}
	return nil
}

// CheckFile checks one file's size.
func (l AttachmentLimits) CheckFile(size int64) error {
	switch {
	case size <= 0:
		return &AttachmentError{Code: AttachmentEmpty}
	case size > l.MaxFileBytes:
		return &AttachmentError{Code: AttachmentFileTooLarge, Limit: l.MaxFileBytes}
	}
	return nil
}

// CheckMessage checks the files one message carries.
func (l AttachmentLimits) CheckMessage(files []Attachment) error {
	if len(files) > l.MaxFiles {
		return &AttachmentError{Code: AttachmentTooManyFiles, Limit: int64(l.MaxFiles)}
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	if total > l.MaxMessageBytes {
		return &AttachmentError{Code: AttachmentMessageTooLarge, Limit: l.MaxMessageBytes}
	}
	return nil
}

// CheckDraft checks whether a further file of size may join the uploader's drafts of the task (they all go with the
// next message).
func (l AttachmentLimits) CheckDraft(drafts []Attachment, size int64) error {
	return l.CheckMessage(append(append([]Attachment{}, drafts...), Attachment{Size: size}))
}

// MaxAttachmentName bounds a stored name (bytes).
const MaxAttachmentName = 255

// AttachmentName makes a client's file name a display name: its last path element (either separator), without
// control and format characters (NUL, newlines, bidi overrides), at most MaxAttachmentName bytes keeping the
// extension; "file" when nothing is left.
func AttachmentName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(raw, "") {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	if len(name) <= MaxAttachmentName {
		return name
	}
	ext := ""
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 16 {
		ext = name[i:]
	}
	return cutUTF8(strings.TrimSuffix(name, ext), MaxAttachmentName-len(ext)) + ext
}

// SniffBytes is how much of a file's start SniffAttachment needs (a tar header ends at 512).
const SniffBytes = 8 << 10

// videoBrands are the ISO media major brands accepted as video.
var videoBrands = map[string]string{
	"isom": "video/mp4", "iso2": "video/mp4", "iso4": "video/mp4", "iso5": "video/mp4", "iso6": "video/mp4",
	"mp41": "video/mp4", "mp42": "video/mp4", "avc1": "video/mp4", "dash": "video/mp4", "M4V ": "video/mp4",
	"qt  ": "video/quicktime",
}

// officeExt are the zip-based office documents (kept whole, never unpacked).
var officeExt = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".odp":  "application/vnd.oasis.opendocument.presentation",
}

// SniffAttachment decides an attachment's content type and kind from the start of its bytes (up to SniffBytes;
// complete when head is the whole file); the name only tells a zip-based office document from a zip archive and a
// gzipped tar from other gzip data. Anything not on the allowlist is an AttachmentError (unsupported_type).
func SniffAttachment(name string, head []byte, complete bool) (string, AttachmentKind, error) {
	if len(head) == 0 {
		return "", "", &AttachmentError{Code: AttachmentEmpty}
	}
	lower := strings.ToLower(name)
	ext := ""
	if i := strings.LastIndexByte(lower, '.'); i >= 0 {
		ext = lower[i:]
	}
	has := func(p string) bool { return bytes.HasPrefix(head, []byte(p)) }
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		return "image/png", AttachmentImage, nil
	case has("\xff\xd8\xff"):
		return "image/jpeg", AttachmentImage, nil
	case has("GIF87a"), has("GIF89a"):
		return "image/gif", AttachmentImage, nil
	case len(head) >= 12 && has("RIFF") && string(head[8:12]) == "WEBP":
		return "image/webp", AttachmentImage, nil
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		if ct, ok := videoBrands[string(head[8:12])]; ok {
			return ct, AttachmentVideo, nil
		}
		return "", "", &AttachmentError{Code: AttachmentUnsupported} // HEIC, AVIF, audio, …
	case has("\x1a\x45\xdf\xa3"):
		return "video/webm", AttachmentVideo, nil
	case has("%PDF-"):
		return "application/pdf", AttachmentDocument, nil
	case has("PK\x03\x04"), has("PK\x05\x06"):
		if ct, ok := officeExt[ext]; ok {
			return ct, AttachmentDocument, nil
		}
		return "application/zip", AttachmentArchive, nil
	case has("\x1f\x8b"):
		if strings.HasSuffix(lower, ".tar.gz") || ext == ".tgz" {
			return "application/gzip", AttachmentArchive, nil
		}
		return "", "", &AttachmentError{Code: AttachmentUnsupported}
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		return "application/x-tar", AttachmentArchive, nil
	}
	if text(head, complete) {
		return "text/plain; charset=utf-8", AttachmentText, nil
	}
	return "", "", &AttachmentError{Code: AttachmentUnsupported}
}

// text reports valid UTF-8 without NUL; a rune cut at the end of an incomplete head counts as valid.
func text(b []byte, complete bool) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	if !complete { // drop a rune the sniff window cut (more of the file follows)
		for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
			if utf8.RuneStart(b[len(b)-i]) {
				if !utf8.FullRune(b[len(b)-i:]) {
					b = b[:len(b)-i]
				}
				break
			}
		}
	}
	return utf8.Valid(b)
}

// NewUserMessageWithAttachments is NewUserMessage for a message that carries attachments files: with at least one
// the text may be empty.
func NewUserMessageWithAttachments(id, taskID, author string, revision int, text string, files int, lim DiscussionLimits,
	now time.Time) (DiscussionMessage, error) {
	if files > 0 && strings.TrimSpace(text) == "" {
		return DiscussionMessage{ID: id, TaskID: taskID, Role: RoleUser, Author: author, PlanRevision: revision,
			Status: MessagePending, SentAt: now, CreatedAt: now, UpdatedAt: now}, nil
	}
	return NewUserMessage(id, taskID, author, revision, text, lim, now)
}
