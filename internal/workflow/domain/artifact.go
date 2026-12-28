package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Agent artifacts (KIN-131, KB KIN-A-29 §1): files an agent returns from an attempt (a plan chat turn or a task
// step) through its outbox. The runner uploads them after the CLI ends; the Control Plane stores them under
// <data>/artifacts/outputs and serves them to project members. Their bytes are untrusted: the kind comes from the
// bytes only (SniffArtifact), anything unknown is binary (download only, never shown inline).

// ArtifactKind is what an artifact is to the UI.
type ArtifactKind string

const (
	ArtifactText     ArtifactKind = "text"     // valid UTF-8 without NUL
	ArtifactMarkdown ArtifactKind = "markdown" // text named .md/.markdown
	ArtifactCSV      ArtifactKind = "csv"      // text named .csv
	ArtifactJSON     ArtifactKind = "json"     // valid JSON named .json
	ArtifactImage    ArtifactKind = "image"    // png, jpeg, gif, webp
	ArtifactPDF      ArtifactKind = "pdf"
	ArtifactOffice   ArtifactKind = "office" // docx, xlsx, pptx, odt, ods, odp
	ArtifactArchive  ArtifactKind = "archive"
	ArtifactBinary   ArtifactKind = "binary" // anything else: download only
)

// Inline reports whether the kind may be served inline (?inline=1): images, pdf and text kinds.
func (k ArtifactKind) Inline() bool {
	switch k {
	case ArtifactImage, ArtifactPDF, ArtifactText, ArtifactMarkdown, ArtifactCSV, ArtifactJSON:
		return true
	}
	return false
}

// Textual reports a text kind (served inline as text/plain).
func (k ArtifactKind) Textual() bool {
	return k == ArtifactText || k == ArtifactMarkdown || k == ArtifactCSV || k == ArtifactJSON
}

// Artifact is one stored file an attempt returned: a task's, or a project file (no task; KIN-699).
type Artifact struct {
	ID          string
	ProjectID   string
	TaskID      string // "" for a project file
	StepID      string // the runner channel step id: a task step or a planning run (PlanningStepPrefix)
	Fence       int64  // the attempt
	RunnerID    string
	MessageID   string // a plan chat turn: the user message it answers; "" for a task step
	Name        string // display name, unique in its attempt
	Size        int64
	SHA256      string // hex
	Kind        ArtifactKind
	ContentType string // sniffed
	CreatedAt   time.Time
}

// Dir is the artifact's directory in the file store: its task's or, for a project file, its project's.
func (a Artifact) Dir() string {
	if a.TaskID == "" {
		return a.ProjectID
	}
	return a.TaskID
}

// Artifact error codes (the runner reports them, the UI words them).
const (
	ArtifactFileTooLarge    = "file_too_large"
	ArtifactAttemptTooLarge = "attempt_too_large"
	ArtifactTooManyFiles    = "too_many_files"
	ArtifactEmpty           = "empty_file"
	ArtifactQuotaExceeded   = "quota_exceeded"
	ArtifactChecksum        = "checksum_mismatch"
	ArtifactInvalidManifest = "invalid_manifest"
	ArtifactUploadBusy      = "upload_busy"
)

// ArtifactError refuses an artifact; Limit is the limit reached when there is one.
type ArtifactError struct {
	Code  string
	Limit int64
}

func (e *ArtifactError) Error() string {
	switch e.Code {
	case ArtifactFileTooLarge:
		return fmt.Sprintf("the file is larger than %d bytes", e.Limit)
	case ArtifactAttemptTooLarge:
		return fmt.Sprintf("the attempt's artifacts are larger than %d bytes", e.Limit)
	case ArtifactTooManyFiles:
		return fmt.Sprintf("an attempt returns at most %d files", e.Limit)
	case ArtifactEmpty:
		return "the file is empty"
	case ArtifactQuotaExceeded:
		return "the artifact storage is full"
	case ArtifactChecksum:
		return "the received file does not match its manifest (size or SHA-256)"
	case ArtifactInvalidManifest:
		return "the file's manifest (size, SHA-256) is missing or malformed"
	case ArtifactUploadBusy:
		return "too many uploads at once; try again shortly"
	}
	return e.Code
}

// ArtifactLimits bound the artifacts of one attempt and of the installation.
type ArtifactLimits struct {
	MaxFileBytes    int64 // one file (Telegram's bot upload ceiling)
	MaxAttemptBytes int64 // all files of one attempt
	MaxFiles        int   // files of one attempt
	Quota           int64 // all stored artifacts of the installation; 0 turns the quota off
}

// DefaultArtifactLimits: 20 files and 50 MiB per attempt, 50 MiB per file, 2 GiB in all.
func DefaultArtifactLimits() ArtifactLimits {
	return ArtifactLimits{MaxFileBytes: 50 << 20, MaxAttemptBytes: 50 << 20, MaxFiles: 20, Quota: 2 << 30}
}

// Validate checks the limits' consistency.
func (l ArtifactLimits) Validate() error {
	switch {
	case l.MaxFileBytes < 1:
		return invalid("maxFileBytes", "out_of_range")
	case l.MaxAttemptBytes < l.MaxFileBytes:
		return invalid("maxAttemptBytes", "out_of_range")
	case l.MaxFiles < 1:
		return invalid("maxFiles", "out_of_range")
	case l.Quota < 0:
		return invalid("quota", "out_of_range")
	}
	return nil
}

// CheckAttempt checks whether a further file of size may join the attempt's stored artifacts.
func (l ArtifactLimits) CheckAttempt(stored []Artifact, size int64) error {
	switch {
	case size <= 0:
		return &ArtifactError{Code: ArtifactEmpty}
	case size > l.MaxFileBytes:
		return &ArtifactError{Code: ArtifactFileTooLarge, Limit: l.MaxFileBytes}
	case len(stored) >= l.MaxFiles:
		return &ArtifactError{Code: ArtifactTooManyFiles, Limit: int64(l.MaxFiles)}
	}
	total := size
	for _, a := range stored {
		total += a.Size
	}
	if total > l.MaxAttemptBytes {
		return &ArtifactError{Code: ArtifactAttemptTooLarge, Limit: l.MaxAttemptBytes}
	}
	return nil
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidArtifactManifest checks the runner's manifest of one file: a positive size and a lowercase hex SHA-256.
func ValidArtifactManifest(size int64, sum string) error {
	if size < 1 || !sha256Hex.MatchString(sum) {
		return &ArtifactError{Code: ArtifactInvalidManifest}
	}
	return nil
}

// SniffArtifact decides an artifact's content type and kind from the start of its bytes (the attachment sniffer);
// the name only tells markdown/csv/json from plain text and containers apart. Anything the sniffer does not accept
// (or video) is binary.
func SniffArtifact(name string, head []byte, complete bool) (string, ArtifactKind, error) {
	if len(head) == 0 {
		return "", "", &ArtifactError{Code: ArtifactEmpty}
	}
	ct, kind, err := SniffAttachment(name, head, complete)
	var ae *AttachmentError
	if errors.As(err, &ae) && ae.Code == AttachmentUnsupported {
		return binaryType, ArtifactBinary, nil
	}
	if err != nil {
		return "", "", err
	}
	switch kind {
	case AttachmentImage:
		return ct, ArtifactImage, nil
	case AttachmentDocument:
		if ct == "application/pdf" {
			return ct, ArtifactPDF, nil
		}
		return ct, ArtifactOffice, nil
	case AttachmentArchive:
		return ct, ArtifactArchive, nil
	case AttachmentText:
		return textArtifact(strings.ToLower(name), head, complete)
	}
	return binaryType, ArtifactBinary, nil // video
}

const binaryType = "application/octet-stream"

func textArtifact(lower string, head []byte, complete bool) (string, ArtifactKind, error) {
	switch {
	case strings.HasSuffix(lower, ".md"), strings.HasSuffix(lower, ".markdown"):
		return "text/markdown; charset=utf-8", ArtifactMarkdown, nil
	case strings.HasSuffix(lower, ".csv"):
		return "text/csv; charset=utf-8", ArtifactCSV, nil
	case strings.HasSuffix(lower, ".json") && (!complete || json.Valid(head)):
		return "application/json", ArtifactJSON, nil
	}
	return "text/plain; charset=utf-8", ArtifactText, nil
}

// StoredArtifact finds the attempt's artifact a re-upload of the file (raw name, size, sha256) would duplicate (KIN-132:
// the runner retries after a lost response and resumes after a restart; the upload is idempotent).
func StoredArtifact(stored []Artifact, raw string, size int64, sha256 string) (Artifact, bool) {
	name := AttachmentName(raw)
	for _, o := range stored {
		if o.Name == name && o.Size == size && o.SHA256 == sha256 {
			return o, true
		}
	}
	return Artifact{}, false
}

// UniqueArtifactName makes raw a display name (AttachmentName: base name, no control characters, ≤ 255 bytes) not
// in taken: "report.md", "report (2).md", … (a double extension such as .tar.gz is kept whole).
func UniqueArtifactName(raw string, taken map[string]bool) string {
	name := AttachmentName(raw)
	if !taken[name] {
		return name
	}
	stem, ext := splitExt(name)
	for i := 2; ; i++ {
		suffix := " (" + strconv.Itoa(i) + ")" + ext
		cand := cutUTF8(stem, MaxAttachmentName-len(suffix)) + suffix
		if !taken[cand] {
			return cand
		}
	}
}

func splitExt(name string) (string, string) {
	lower := strings.ToLower(name)
	for _, e := range []string{".tar.gz", ".tar.bz2", ".tar.xz"} {
		if strings.HasSuffix(lower, e) && len(name) > len(e) {
			return name[:len(name)-len(e)], name[len(name)-len(e):]
		}
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 16 {
		return name[:i], name[i:]
	}
	return name, ""
}
