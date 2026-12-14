package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// YouTrackProjects is GET /api/integrations/youtrack/projects (KIN-321): the projects the token can see as of the last
// reading. Refreshing runs in the background; the client polls while check.status is pending.
type YouTrackProjects struct {
	Projects  []YouTrackProject `json:"projects"` // the first matches
	Total     int               `json:"total"`    // all matches
	Truncated bool              `json:"truncated"`
	ReadAt    *time.Time        `json:"readAt"` // last successful reading; null: never
	Check     Check             `json:"check"`
}

// YouTrackProject is a project to choose; LinkedTo is the project that already uses it.
type YouTrackProject struct {
	ShortName string         `json:"shortName"`
	Name      string         `json:"name"`
	Archived  bool           `json:"archived"`
	LinkedTo  *LinkedProject `json:"linkedTo"`
}

// LinkedProject names a project of this installation.
type LinkedProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func youtrackProjectsView(v app.YouTrackProjectsView) YouTrackProjects {
	out := YouTrackProjects{Projects: make([]YouTrackProject, 0, len(v.Choices)), Total: v.Total, Truncated: v.List.Truncated,
		ReadAt: v.List.ReadAt, Check: checkView(v.List.Check)}
	for _, c := range v.Choices {
		p := YouTrackProject{ShortName: c.ShortName, Name: c.Name, Archived: c.Archived}
		if c.LinkedTo != nil {
			p.LinkedTo = &LinkedProject{ID: c.LinkedTo.ID, Name: c.LinkedTo.Name}
		}
		out.Projects = append(out.Projects, p)
	}
	return out
}

func (h *Handler) youtrackProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.YouTrackProjects(r.Context(), p, r.URL.Query().Get("query"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, youtrackProjectsView(v))
}

func (h *Handler) refreshYouTrackProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.RefreshYouTrackProjects(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, youtrackProjectsView(v))
}
