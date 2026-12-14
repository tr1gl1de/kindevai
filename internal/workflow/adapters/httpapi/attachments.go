package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Plan chat attachments (KIN-123): upload a draft (multipart, one part "file", streamed — never parsed into memory
// or temp files by net/http), remove a draft (or, for a manager, delete a sent file: KIN-229), download. Downloads are served as attachments (inline only for
// raster images, for previews) with nosniff and a sandbox CSP, so a stored file never runs as a page of this origin.

// AttachmentView is one attachment.
type AttachmentView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
	Kind        string    `json:"kind"` // image | video | text | document | archive
	CreatedAt   time.Time `json:"createdAt"`
	// PurgedAt is set once the file was removed (KIN-229) and PurgeReason says why (task_finished | expired |
	// deleted): only the metadata is left, the download answers 410.
	PurgedAt    *time.Time `json:"purgedAt,omitempty"`
	PurgeReason string     `json:"purgeReason,omitempty"`
	// KeepUntil is set on a file from before the retention rules while an upgrade keeps it (KIN-297).
	KeepUntil *time.Time `json:"keepUntil,omitempty"`
}

// KeptAttachmentsView is GET /api/attachments/kept (KIN-297): files from before the retention rules, in the projects
// the user manages, that the rules leave alone until Until (null: there are none). Tasks names at most 20 of them.
type KeptAttachmentsView struct {
	Files int            `json:"files"`
	Bytes int64          `json:"bytes"`
	Until *time.Time     `json:"until"`
	Tasks []KeptTaskView `json:"tasks"`
}

// KeptTaskView is a task with such files.
type KeptTaskView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Files int    `json:"files"`
}

// AttachmentLimitsView is the attachment limits a message must keep.
type AttachmentLimitsView struct {
	MaxFileBytes    int64 `json:"maxFileBytes"`
	MaxMessageBytes int64 `json:"maxMessageBytes"`
	MaxFiles        int   `json:"maxFiles"`
}

// RequestLimitsView is GET /api/attachments/limits (KIN-368): what a new task or card may carry and how long its files
// are kept, so that the form says it before anything is sent. Files is false when uploads are off.
type RequestLimitsView struct {
	Files          bool  `json:"files"`
	MaxFileBytes   int64 `json:"maxFileBytes"`
	MaxTotalBytes  int64 `json:"maxTotalBytes"`
	MaxFiles       int   `json:"maxFiles"`
	MaxDescription int   `json:"maxDescription"` // bytes
	// Retention: after the task finished, after it failed, and in any case (0: no such limit).
	FinishedGraceSec int64 `json:"finishedGraceSec"`
	FailedGraceSec   int64 `json:"failedGraceSec"`
	MaxAgeDays       int64 `json:"maxAgeDays"`
}

func (h *Handler) requestLimits(w http.ResponseWriter, r *http.Request) {
	if _, ok := principal(w, r); !ok {
		return
	}
	l := h.Service.AttachmentLimitsInUse()
	httpx.WriteJSON(w, http.StatusOK, RequestLimitsView{Files: h.Service.TaskFilesOn(), MaxFileBytes: l.MaxFileBytes,
		MaxTotalBytes: l.MaxMessageBytes, MaxFiles: l.MaxFiles, MaxDescription: domain.MaxTaskDescription,
		FinishedGraceSec: int64(l.TerminalGrace / time.Second), FailedGraceSec: int64(l.FailedTaskGrace() / time.Second),
		MaxAgeDays: int64(l.MaxAge / (24 * time.Hour))})
}

// AttachmentErrorBody refuses an attachment: error is the code (file_too_large | message_too_large | too_many_files
// | unsupported_type | empty_file | quota_exceeded | upload_busy), limit the limit reached.
type AttachmentErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
}

func attachmentView(a domain.Attachment, now time.Time) AttachmentView {
	v := AttachmentView{ID: a.ID, Name: a.Name, Size: a.Size, ContentType: a.ContentType, Kind: string(a.Kind),
		CreatedAt: a.CreatedAt}
	if a.Purged() {
		at := a.PurgedAt
		v.PurgedAt, v.PurgeReason = &at, string(a.PurgeReason)
	} else if keep := a.KeepUntil; keep.After(now) {
		v.KeepUntil = &keep
	}
	return v
}

func attachmentViews(list []domain.Attachment, now time.Time) []AttachmentView {
	out := make([]AttachmentView, 0, len(list))
	for _, a := range list {
		out = append(out, attachmentView(a, now))
	}
	return out
}

func (h *Handler) registerAttachments(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/tasks/{id}/discussion/attachments", h.uploadAttachment)
	mux.HandleFunc("GET /api/tasks/{id}/discussion/attachments/{att}", h.downloadAttachment)
	mux.HandleFunc("DELETE /api/tasks/{id}/discussion/attachments/{att}", h.removeAttachment)
	mux.HandleFunc("GET /api/attachments/kept", h.keptAttachments)
	mux.HandleFunc("GET /api/attachments/limits", h.requestLimits)
	mux.HandleFunc("POST /api/tasks/{id}/files", h.uploadTaskFile)
	mux.HandleFunc("GET /api/tasks/{id}/files/{att}", h.downloadAttachment)
	mux.HandleFunc("DELETE /api/tasks/{id}/files/{att}", h.removeAttachment)
}

func (h *Handler) keptAttachments(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	k, err := h.Service.KeptAttachmentsAs(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	v := KeptAttachmentsView{Files: k.Files, Bytes: k.Bytes, Tasks: make([]KeptTaskView, 0, len(k.Tasks))}
	if k.Files > 0 {
		v.Until = &k.Until
	}
	for _, t := range k.Tasks {
		v.Tasks = append(v.Tasks, KeptTaskView{ID: t.ID, Title: t.Title, Files: t.Files})
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

var attachmentStatus = map[string]int{
	domain.AttachmentFileTooLarge:    http.StatusRequestEntityTooLarge,
	domain.AttachmentMessageTooLarge: http.StatusRequestEntityTooLarge,
	domain.AttachmentTooManyFiles:    http.StatusConflict,
	domain.AttachmentUnsupported:     http.StatusUnsupportedMediaType,
	domain.AttachmentEmpty:           http.StatusUnprocessableEntity,
	domain.AttachmentQuotaExceeded:   http.StatusInsufficientStorage,
	domain.AttachmentUploadBusy:      http.StatusTooManyRequests,
	domain.AttachmentDraftsTooLarge:  http.StatusRequestEntityTooLarge,
}

// attachmentFail maps attachment errors, then the discussion's.
func (h *Handler) attachmentFail(w http.ResponseWriter, err error) {
	var ae *domain.AttachmentError
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &ae):
		code, ok := attachmentStatus[ae.Code]
		if !ok {
			code = http.StatusUnprocessableEntity
		}
		httpx.WriteJSON(w, code, AttachmentErrorBody{Error: ae.Code, Message: ae.Error(), Limit: ae.Limit})
	case errors.As(err, &tooBig):
		l := h.Service.AttachmentLimitsInUse()
		httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, AttachmentErrorBody{Error: domain.AttachmentFileTooLarge,
			Message: "the file is too large", Limit: l.MaxFileBytes})
	case errors.Is(err, domain.ErrAttachmentPurged):
		httpx.WriteError(w, http.StatusGone, "attachment_purged", "the file was removed; only its name and size are kept")
	case errors.Is(err, app.ErrAttachmentsUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "attachments_unavailable", "attachments are not configured")
	default:
		h.discussionFail(w, err)
	}
}

func (h *Handler) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	h.receiveFile(w, r, h.Service.UploadAttachment)
}

// uploadTaskFile is POST /api/tasks/{id}/files (KIN-368).
func (h *Handler) uploadTaskFile(w http.ResponseWriter, r *http.Request) {
	h.receiveFile(w, r, h.Service.UploadTaskFile)
}

func (h *Handler) receiveFile(w http.ResponseWriter, r *http.Request,
	store func(ctx context.Context, p auth.Principal, taskID, name string, body io.Reader) (domain.Attachment, error)) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	part, err := httpx.FilePart(w, r, h.Service.AttachmentLimitsInUse().MaxFileBytes)
	switch {
	case errors.Is(err, httpx.ErrNotMultipart):
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be multipart/form-data")
		return
	case errors.Is(err, httpx.ErrFileRequired):
		h.fail(w, &domain.ValidationError{Field: "file", Code: "file_required"})
		return
	case err != nil:
		h.attachmentFail(w, err)
		return
	}
	defer func() { _ = part.Close() }()
	a, err := store(r.Context(), p, r.PathValue("id"), part.FileName(), part)
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, attachmentView(a, h.now()))
}

func (h *Handler) removeAttachment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.RemoveAttachment(r.Context(), p, r.PathValue("id"), r.PathValue("att")); err != nil {
		h.attachmentFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) downloadAttachment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	a, f, err := h.Service.OpenAttachment(r.Context(), p, r.PathValue("id"), r.PathValue("att"))
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	httpx.ServeUntrustedFile(w, r, httpx.UntrustedFile{Name: a.Name, ContentType: a.ContentType,
		Inline: a.Kind == domain.AttachmentImage, SHA256: a.SHA256, Modified: a.CreatedAt}, f)
}
