package httpapi

import (
	"errors"
	"mime"
	"net/http"
	"strings"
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

func (h *Handler) registerArtifacts(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/artifacts", h.listArtifacts)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{art}", h.downloadArtifact)
	mux.HandleFunc("DELETE /api/tasks/{id}/artifacts/{art}", h.deleteArtifact)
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
	// One audit row per download: not for a resumed range or a cache revalidation (any member could flood the log).
	rng := r.Header.Get("Range")
	audit := (rng == "" || strings.HasPrefix(rng, "bytes=0-")) && r.Header.Get("If-None-Match") == "" &&
		r.Header.Get("If-Modified-Since") == ""
	a, f, err := h.Service.OpenArtifact(r.Context(), p, r.PathValue("id"), r.PathValue("art"), audit)
	if err != nil {
		h.artifactFail(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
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
