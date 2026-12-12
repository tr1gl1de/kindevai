package httpapi

import (
	"errors"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Card attachments (KIN-250): list, upload (multipart, one part "file", streamed), download (attachment, inline
// only for raster images, nosniff, sandbox CSP), delete.

func (h *Handler) registerAttachments(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/issues/{key}/attachments", h.attachments)
	mux.HandleFunc("POST /api/issues/{key}/attachments", h.write(h.uploadAttachment))
	mux.HandleFunc("GET /api/issues/{key}/attachments/{id}", h.downloadAttachment)
	mux.HandleFunc("DELETE /api/issues/{key}/attachments/{id}", h.write(h.deleteAttachment))
}

var attachmentStatus = map[string]int{
	domain.AttachmentFileTooLarge:  http.StatusRequestEntityTooLarge,
	domain.AttachmentCardTooLarge:  http.StatusRequestEntityTooLarge,
	domain.AttachmentTooManyFiles:  http.StatusConflict,
	domain.AttachmentUnsupported:   http.StatusUnsupportedMediaType,
	domain.AttachmentEmpty:         http.StatusUnprocessableEntity,
	domain.AttachmentQuotaExceeded: http.StatusInsufficientStorage,
	domain.AttachmentUploadBusy:    http.StatusTooManyRequests,
}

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
		httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, AttachmentErrorBody{Error: domain.AttachmentFileTooLarge,
			Message: "the file is too large", Limit: h.Service.Intake.Limits().MaxFileBytes})
	case errors.Is(err, domain.ErrAttachmentPurged):
		httpx.WriteError(w, http.StatusGone, "attachment_purged", "the file was removed; only its name and size are kept")
	case errors.Is(err, app.ErrAttachmentsUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "attachments_unavailable", "attachments are not configured")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) attachments(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	l, err := h.Service.Attachments(r.Context(), a, r.PathValue("key"))
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	v := CardAttachmentsView{Attachments: make([]CardAttachmentView, 0, len(l.Items)), CanUpload: l.CanUpload,
		Limits: CardAttachmentLimitsView{MaxFileBytes: l.Limits.MaxFileBytes, MaxCardBytes: l.Limits.MaxCardBytes,
			MaxCardFiles: l.Limits.MaxCardFiles}}
	for _, f := range l.Items {
		v.Attachments = append(v.Attachments, cardAttachmentView(f, l.Names[f.UploadedBy], l.CanDelete[f.ID]))
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func cardAttachmentView(f domain.Attachment, uploader string, canDelete bool) CardAttachmentView {
	v := CardAttachmentView{ID: f.ID, Name: f.Name, Size: f.Size, ContentType: f.ContentType, Kind: f.Kind,
		CreatedAt: f.CreatedAt, UploadedBy: f.UploadedBy, UploaderName: uploader, CanDelete: canDelete}
	if f.Purged() {
		at := f.PurgedAt
		v.PurgedAt, v.PurgeReason = &at, string(f.PurgeReason)
	}
	return v
}

func (h *Handler) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	if h.Service.Intake == nil {
		h.attachmentFail(w, app.ErrAttachmentsUnavailable)
		return
	}
	part, err := httpx.FilePart(w, r, h.Service.Intake.Limits().MaxFileBytes)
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
	f, err := h.Service.UploadAttachment(r.Context(), a, r.PathValue("key"), part.FileName(), part)
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, cardAttachmentView(f, a.Login, true))
}

func (h *Handler) downloadAttachment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	f, body, err := h.Service.OpenAttachment(r.Context(), a, r.PathValue("key"), r.PathValue("id"))
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	defer func() { _ = body.Close() }()
	httpx.ServeUntrustedFile(w, r, httpx.UntrustedFile{Name: f.Name, ContentType: f.ContentType, Inline: f.Kind == "image",
		SHA256: f.SHA256, Modified: f.CreatedAt}, body)
}

func (h *Handler) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	if err := h.Service.DeleteAttachment(r.Context(), a, r.PathValue("key"), r.PathValue("id")); err != nil {
		h.attachmentFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
