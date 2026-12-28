package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Project files (KIN-699): files of the project's chat, for the Owner and the project's admins; 404 for anyone else.
// The download is the task artifacts' one: same headers, ?inline=1 and audit.

// ProjectFileListView is GET /api/projects/{id}/files, newest first.
type ProjectFileListView struct {
	Files []ArtifactView `json:"files"`
}

func (h *Handler) listProjectFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	list, err := h.Service.ProjectFiles(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.artifactFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ProjectFileListView{Files: artifactViews(list)})
}

func (h *Handler) downloadProjectFile(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	d, err := h.Service.OpenProjectFile(r.Context(), p, r.PathValue("id"), r.PathValue("fileId"))
	if err != nil {
		h.artifactFail(w, err)
		return
	}
	h.serveArtifact(w, r, d)
}
