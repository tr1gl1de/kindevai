package httpapi

import (
	"errors"
	"io"
	"mime"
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

// Timeouts of one transfer: a 20 MiB file over a slow mobile link takes minutes (the server's own 30 s/60 s read
// and write timeouts are for JSON requests).
const (
	uploadTimeout   = 15 * time.Minute
	downloadTimeout = 15 * time.Minute
	// uploadIdle is the longest an upload may send nothing: a stalled client frees its upload slot.
	uploadIdle     = time.Minute
	multipartSlack = 64 << 10 // multipart headers and boundaries around the file
)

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
	rc := http.NewResponseController(w)
	end := time.Now().Add(uploadTimeout)
	_ = rc.SetWriteDeadline(end) // not every writer supports deadlines (tests); the server's defaults stay then
	r.Body = http.MaxBytesReader(w, &idleReader{r: r.Body, rc: rc, end: end},
		h.Service.AttachmentLimitsInUse().MaxFileBytes+multipartSlack)
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be multipart/form-data")
		return
	}
	part, err := mr.NextPart()
	if err != nil {
		h.attachmentFail(w, maxBytes(err, &domain.ValidationError{Field: "file", Code: "file_required"}))
		return
	}
	defer func() { _ = part.Close() }()
	if part.FormName() != "file" || part.FileName() == "" {
		h.fail(w, &domain.ValidationError{Field: "file", Code: "file_required"})
		return
	}
	a, err := h.Service.UploadAttachment(r.Context(), p, r.PathValue("id"), part.FileName(), part)
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, attachmentView(a))
}

// idleReader moves the connection's read deadline before every read: at most uploadIdle without data, never past
// end (the whole upload's bound).
type idleReader struct {
	r   io.ReadCloser
	rc  *http.ResponseController
	end time.Time
}

func (i *idleReader) Read(p []byte) (int, error) {
	at := time.Now().Add(uploadIdle)
	if at.After(i.end) {
		at = i.end
	}
	_ = i.rc.SetReadDeadline(at)
	return i.r.Read(p)
}

func (i *idleReader) Close() error { return i.r.Close() }

// maxBytes keeps a body-size error, otherwise err.
func maxBytes(got, otherwise error) error {
	var tooBig *http.MaxBytesError
	if errors.As(got, &tooBig) {
		return got
	}
	return otherwise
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
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
	disposition := "attachment"
	if a.Kind == domain.AttachmentImage {
		disposition = "inline" // previews; raster images only (SVG is stored as text)
	}
	hd := w.Header()
	hd.Set("Content-Type", a.ContentType)
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": a.Name}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", disposition)
	}
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", `"`+a.SHA256+`"`)
	http.ServeContent(w, r, "", a.CreatedAt, f)
}
