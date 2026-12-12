package httpapi

import (
	"errors"
	"net/http"
	"time"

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
}

// AttachmentLimitsView is the attachment limits a message must keep.
type AttachmentLimitsView struct {
	MaxFileBytes    int64 `json:"maxFileBytes"`
	MaxMessageBytes int64 `json:"maxMessageBytes"`
	MaxFiles        int   `json:"maxFiles"`
}

// AttachmentErrorBody refuses an attachment: error is the code (file_too_large | message_too_large | too_many_files
// | unsupported_type | empty_file | quota_exceeded | upload_busy), limit the limit reached.
type AttachmentErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
}

func attachmentView(a domain.Attachment) AttachmentView {
	v := AttachmentView{ID: a.ID, Name: a.Name, Size: a.Size, ContentType: a.ContentType, Kind: string(a.Kind),
		CreatedAt: a.CreatedAt}
	if a.Purged() {
		at := a.PurgedAt
		v.PurgedAt, v.PurgeReason = &at, string(a.PurgeReason)
	}
	return v
}

func attachmentViews(list []domain.Attachment) []AttachmentView {
	out := make([]AttachmentView, 0, len(list))
	for _, a := range list {
		out = append(out, attachmentView(a))
	}
	return out
}

func (h *Handler) registerAttachments(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/tasks/{id}/discussion/attachments", h.uploadAttachment)
	mux.HandleFunc("GET /api/tasks/{id}/discussion/attachments/{att}", h.downloadAttachment)
	mux.HandleFunc("DELETE /api/tasks/{id}/discussion/attachments/{att}", h.removeAttachment)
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
	a, err := h.Service.UploadAttachment(r.Context(), p, r.PathValue("id"), part.FileName(), part)
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, attachmentView(a))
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
