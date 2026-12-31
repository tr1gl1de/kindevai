package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Files of chat messages, under a project's chat and the caller's own main chat alike:
//
//	GET    .../orchestrator/attachments/limits   what one message may carry
//	POST   .../orchestrator/attachments          upload a draft (multipart, one part "file", streamed) → 201 AttachmentView
//	GET    .../orchestrator/attachments/{att}    download: a sent file for a reader of the chat, a draft for its uploader
//	DELETE .../orchestrator/attachments/{att}    remove one's own draft → 204
//
// A draft is sent by naming its id in POST .../messages ("attachments"). A download is served as an attachment (inline
// only for raster images, for previews) with nosniff and a sandbox CSP, so a stored file never runs as a page of this
// origin. 404 is the answer to everything the caller may not see, a file of another chat and another person's draft
// included.

// AttachmentView is one file of a chat message. Name is text a person or a program wrote: render as text.
type AttachmentView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
	Kind        string    `json:"kind"` // image | video | text | document | archive
	CreatedAt   time.Time `json:"createdAt"`
}

// AttachmentLimitsView is GET .../orchestrator/attachments/limits: the bounds of one message's files, in bytes and files.
type AttachmentLimitsView struct {
	MaxFileBytes    int64 `json:"maxFileBytes"`
	MaxMessageBytes int64 `json:"maxMessageBytes"`
	MaxFiles        int   `json:"maxFiles"`
}

// AttachmentErrorBody refuses a file: error is the code (file_too_large | message_too_large | too_many_files |
// unsupported_type | empty_file | quota_exceeded | upload_busy | drafts_too_large), limit the bound reached (bytes or
// files) when there is one.
type AttachmentErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
}

// AttachmentStatus is the HTTP status of each refusal code.
var AttachmentStatus = map[string]int{
	domain.AttachmentFileTooLarge:    http.StatusRequestEntityTooLarge,
	domain.AttachmentMessageTooLarge: http.StatusRequestEntityTooLarge,
	domain.AttachmentTooManyFiles:    http.StatusConflict,
	domain.AttachmentUnsupported:     http.StatusUnsupportedMediaType,
	domain.AttachmentEmpty:           http.StatusUnprocessableEntity,
	domain.AttachmentQuotaExceeded:   http.StatusInsufficientStorage,
	domain.AttachmentUploadBusy:      http.StatusTooManyRequests,
	domain.AttachmentDraftsTooLarge:  http.StatusRequestEntityTooLarge,
}

func attachmentView(a domain.Attachment) AttachmentView {
	return AttachmentView{ID: a.ID, Name: a.Name, Size: a.Size, ContentType: a.ContentType, Kind: a.Kind, CreatedAt: a.CreatedAt}
}

func attachmentViews(list []domain.Attachment) []AttachmentView {
	if len(list) == 0 {
		return nil
	}
	out := make([]AttachmentView, 0, len(list))
	for _, a := range list {
		out = append(out, attachmentView(a))
	}
	return out
}

func (h *Handler) registerAttachments(mux httpx.Router, base string) {
	mux.HandleFunc("GET "+base+"/attachments/limits", h.attachmentLimits)
	mux.HandleFunc("POST "+base+"/attachments", h.uploadAttachment)
	mux.HandleFunc("GET "+base+"/attachments/{att}", h.downloadAttachment)
	mux.HandleFunc("DELETE "+base+"/attachments/{att}", h.removeAttachment)
}

// attachmentFail answers an attachment's refusal and reports whether err was one.
func attachmentFail(w http.ResponseWriter, err error) bool {
	var ae *domain.AttachmentError
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &ae):
		status, ok := AttachmentStatus[ae.Code]
		if !ok {
			status = http.StatusUnprocessableEntity
		}
		httpx.WriteJSON(w, status, AttachmentErrorBody{Error: ae.Code, Message: ae.Error(), Limit: ae.Limit})
	case errors.As(err, &tooBig):
		// The bound is the chat's (GET .../attachments/limits): the body was cut off before the upload reached the service.
		httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, AttachmentErrorBody{Error: domain.AttachmentFileTooLarge, Message: "the file is too large"})
	case errors.Is(err, domain.ErrUnknownAttachment):
		httpx.WriteError(w, http.StatusBadRequest, "unknown_attachment", "a file of the message is not your unsent upload in this chat")
	case errors.Is(err, domain.ErrAttachmentSent):
		httpx.WriteError(w, http.StatusConflict, "attachment_sent", "the file was sent with a message and stays with it")
	case errors.Is(err, domain.ErrAttachmentsOff):
		httpx.WriteError(w, http.StatusServiceUnavailable, "attachments_unavailable", "attachments are not configured")
	default:
		return false
	}
	return true
}

func (h *Handler) attachmentLimits(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	l, err := h.Service.AttachmentLimits(r.Context(), p, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, AttachmentLimitsView{MaxFileBytes: l.MaxFileBytes, MaxMessageBytes: l.MaxMessageBytes, MaxFiles: l.MaxFiles})
}

func (h *Handler) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	// The rights and the bounds first: nothing of the body is read for a caller who may not upload.
	l, err := h.Service.AttachmentLimits(r.Context(), p, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	part, err := httpx.FilePart(w, r, l.MaxFileBytes)
	switch {
	case errors.Is(err, httpx.ErrNotMultipart):
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be multipart/form-data")
		return
	case errors.Is(err, httpx.ErrFileRequired):
		httpx.WriteError(w, http.StatusBadRequest, "file_required", `the first part must be a file named "file"`)
		return
	case err != nil:
		h.fail(w, err)
		return
	}
	defer func() { _ = part.Close() }()
	a, err := h.Service.UploadAttachment(r.Context(), p, id, part.FileName(), part)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, attachmentView(a))
}

func (h *Handler) downloadAttachment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	a, f, err := h.Service.OpenAttachment(r.Context(), p, id, r.PathValue("att"))
	if err != nil {
		h.fail(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	httpx.ServeUntrustedFile(w, r, httpx.UntrustedFile{Name: a.Name, ContentType: a.ContentType, Inline: a.Kind == "image",
		SHA256: a.SHA256, Modified: a.CreatedAt}, f)
}

func (h *Handler) removeAttachment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	if err := h.Service.RemoveAttachment(r.Context(), p, id, r.PathValue("att")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
