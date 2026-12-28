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

// Agent artifacts (KIN-131): list, download, delete. Any member of the task's project (Viewer included) lists and
// downloads; the platform Owner deletes. Downloads are attachments with nosniff and a sandbox CSP; ?inline=1 serves
// images, pdf and text kinds inline (text kinds as text/plain), never anything else.

// ArtifactView is one agent artifact.
type ArtifactView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	Kind        string    `json:"kind"` // text | markdown | csv | json | image | pdf | office | archive | binary
	ContentType string    `json:"contentType"`
	SHA256      string    `json:"sha256"`
	StepID      string    `json:"stepId"`
	Fence       int64     `json:"fence"`
	MessageID   string    `json:"messageId,omitempty"` // a plan chat turn: the user message it answers
	Inline      bool      `json:"inline"`              // ?inline=1 is allowed
	CreatedAt   time.Time `json:"createdAt"`
}

// ArtifactGroupView is the artifacts of one attempt (a plan chat turn or a task step), oldest first.
type ArtifactGroupView struct {
	StepID    string         `json:"stepId"`
	Fence     int64          `json:"fence"`
	MessageID string         `json:"messageId,omitempty"`
	Artifacts []ArtifactView `json:"artifacts"`
}

// ArtifactListView is GET /api/tasks/{id}/artifacts: the attempts' groups, newest first.
type ArtifactListView struct {
	Groups    []ArtifactGroupView `json:"groups"`
	CanDelete bool                `json:"canDelete"`
}

func artifactView(a domain.Artifact) ArtifactView {
	return ArtifactView{ID: a.ID, Name: a.Name, Size: a.Size, Kind: string(a.Kind), ContentType: a.ContentType,
		SHA256: a.SHA256, StepID: a.StepID, Fence: a.Fence, MessageID: a.MessageID, Inline: a.Kind.Inline(),
		CreatedAt: a.CreatedAt}
}

func artifactViews(list []domain.Artifact) []ArtifactView {
	out := make([]ArtifactView, 0, len(list))
	for _, a := range list {
		out = append(out, artifactView(a))
	}
	return out
}

// artifactGroups groups newest-first artifacts by attempt: groups newest first, files oldest first.
func artifactGroups(list []domain.Artifact) []ArtifactGroupView {
	type key struct {
		step  string
		fence int64
	}
	idx := map[key]int{}
	out := []ArtifactGroupView{}
	for _, a := range list {
		k := key{a.StepID, a.Fence}
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, ArtifactGroupView{StepID: a.StepID, Fence: a.Fence, MessageID: a.MessageID})
		}
		out[i].Artifacts = append([]ArtifactView{artifactView(a)}, out[i].Artifacts...)
	}
	return out
}

func (h *Handler) registerArtifacts(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/artifacts", h.listArtifacts)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{art}", h.downloadArtifact)
	mux.HandleFunc("DELETE /api/tasks/{id}/artifacts/{art}", h.deleteArtifact)
	mux.HandleFunc("GET /api/projects/{id}/files", h.listProjectFiles)
	mux.HandleFunc("GET /api/projects/{id}/files/{fileId}", h.downloadProjectFile)
}

func (h *Handler) artifactFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrArtifactsUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "artifacts_unavailable", "agent artifacts are not configured")
	case errors.Is(err, app.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner may delete an artifact")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "artifact not found")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) listArtifacts(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	list, err := h.Service.TaskArtifacts(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.artifactFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ArtifactListView{Groups: artifactGroups(list), CanDelete: p.Owner})
}

func (h *Handler) deleteArtifact(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.DeleteArtifact(r.Context(), p, r.PathValue("id"), r.PathValue("art")); err != nil {
		h.artifactFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	d, err := h.Service.OpenArtifact(r.Context(), p, r.PathValue("id"), r.PathValue("art"))
	if err != nil {
		h.artifactFail(w, err)
		return
	}
	h.serveArtifact(w, r, d)
}

// SendAttachment sends an opened artifact to a client outside the panel (KIN-706): as the panel's download, never inline.
func (h *Handler) SendAttachment(w http.ResponseWriter, r *http.Request, d app.ArtifactDownload) {
	plain := r.Clone(r.Context())
	plain.URL.RawQuery = ""
	h.serveArtifact(w, plain, d)
}

// serveArtifact sends an opened artifact with the download headers, audited, and closes it.
func (h *Handler) serveArtifact(w http.ResponseWriter, r *http.Request, d app.ArtifactDownload) {
	defer func() { _ = d.File.Close() }()
	a, f := d.Artifact, d.File
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(httpx.DownloadTimeout))
	disposition, ct := "attachment", a.ContentType
	if a.Kind == domain.ArtifactBinary || a.Kind == domain.ArtifactArchive || a.Kind == domain.ArtifactOffice {
		ct = "application/octet-stream"
	}
	if r.URL.Query().Get("inline") == "1" && a.Kind.Inline() {
		disposition = "inline"
		if a.Kind.Textual() {
			ct = "text/plain; charset=utf-8" // never rendered as markup by the browser
		}
	}
	hd := w.Header()
	hd.Set("Content-Type", ct)
	name, tag := a.Name, a.SHA256
	if d.SentTag != "" {
		name, tag = d.SentName, d.SentTag
	}
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": name}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", disposition)
	}
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", `"`+tag+`"`)
	// KIN-198: audited by what the response sends, decided when http.ServeContent picks its status.
	aw := &auditedDownload{ResponseWriter: w, audit: func(code int) error {
		if r.Method != http.MethodGet || code != http.StatusOK && code != http.StatusPartialContent {
			return nil // a HEAD, 304 or 416 sends no file
		}
		err := h.Service.RecordArtifactDownload(r.Context(), d, code == http.StatusPartialContent)
		if err != nil {
			h.logger().Error("artifact download not audited, refused", "err", err)
		}
		return err
	}}
	http.ServeContent(aw, r, "", a.CreatedAt, f)
}

// auditedDownload calls audit with the status before it is written. When audit fails, the client gets a 500 and
// none of the file: no download leaves unaudited.
type auditedDownload struct {
	http.ResponseWriter
	audit   func(code int) error
	wrote   bool
	refused bool
}

func (w *auditedDownload) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if err := w.audit(code); err != nil {
		w.refused = true
		clear(w.Header()) // nothing of the file's headers (length, range, name) goes with the error
		httpx.WriteError(w.ResponseWriter, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditedDownload) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return 0, errDownloadRefused
	}
	return w.ResponseWriter.Write(b)
}

// ReadFrom keeps the inner writer's io.ReaderFrom (sendfile) for http.ServeContent's copy.
func (w *auditedDownload) ReadFrom(r io.Reader) (int64, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return 0, errDownloadRefused
	}
	return io.Copy(w.ResponseWriter, r)
}

// Unwrap lets http.ResponseController reach the connection (write deadlines).
func (w *auditedDownload) Unwrap() http.ResponseWriter { return w.ResponseWriter }

var errDownloadRefused = errors.New("download refused: not audited")
