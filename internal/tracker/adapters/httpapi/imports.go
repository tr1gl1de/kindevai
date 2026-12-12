package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// ImportStatusView is GET /api/projects/{id}/tracker/import and the answer of its actions (Owner / project admin,
// KIN-252): whether the linked YouTrack project can be imported, and the latest import.
type ImportStatusView struct {
	Available     bool        `json:"available"`
	Reason        string      `json:"reason,omitempty"`        // not_local_tracker | not_linked | source_not_connected
	SourceProject string      `json:"sourceProject,omitempty"` // the linked YouTrack project, e.g. "KIN"
	Import        *ImportView `json:"import"`
}

// ImportView is a preview with the import it led to.
type ImportView struct {
	ID            string              `json:"id"`
	State         string              `json:"state"` // previewing | ready | importing | linking | completed | failed | cancelled
	SourceProject string              `json:"sourceProject"`
	CanContinue   bool                `json:"canContinue"` // failed on the way: start continues it
	Error         string              `json:"error,omitempty"`
	Truncated     bool                `json:"truncated"` // more open issues than one import takes
	Counts        ImportCountsView    `json:"counts"`
	States        []ImportStateView   `json:"states"`  // of the issues to import (or imported)
	Skipped       []ImportSkippedView `json:"skipped"` // the first 50 left out
	CreatedAt     time.Time           `json:"createdAt"`
	FinishedAt    *time.Time          `json:"finishedAt,omitempty"`
}

// ImportCountsView counts issues (found = the sum of the next five) and what else was imported or left out.
type ImportCountsView struct {
	Found           int `json:"found"`
	Pending         int `json:"pending"`  // not imported yet
	Imported        int `json:"imported"` // cards created
	Existing        int `json:"existing"` // on the board since an earlier import: not changed
	Deleted         int `json:"deleted"`  // imported earlier and deleted from the board: not created again
	Skipped         int `json:"skipped"`
	Attachments     int `json:"attachments"` // files that stay in YouTrack
	Comments        int `json:"comments"`
	CommentsSkipped int `json:"commentsSkipped"`
	LabelsSkipped   int `json:"labelsSkipped"`
	TextsCut        int `json:"textsCut"`
	Links           int `json:"links"`
	LinksSkipped    int `json:"linksSkipped"`
}

// ImportStateView maps a YouTrack state ("" = none) onto a board column.
type ImportStateView struct {
	Name     string `json:"name"`
	Count    int    `json:"count"`
	ColumnID string `json:"columnId"`
}

// ImportSkippedView is an issue left out: restricted | resolved | gone | invalid.
type ImportSkippedView struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// StartImportRequest is POST /api/projects/{id}/tracker/import/start: import the preview importId; stateColumns
// (state name -> column id) overrides the suggested columns.
type StartImportRequest struct {
	ImportID     string            `json:"importId"`
	StateColumns map[string]string `json:"stateColumns,omitempty"`
}

// ImportHandler serves the import of YouTrack issues (KIN-252). The handlers only queue work for the outbox.
type ImportHandler struct {
	Imports *app.Imports
	// Limiter bounds previews and starts per user; nil = no limit.
	Limiter *ratelimit.Limiter
	Errors  *Handler // the tracker API's error answers
}

// Register mounts the routes.
func (h *ImportHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{id}/tracker/import", h.status)
	mux.HandleFunc("POST /api/projects/{id}/tracker/import/preview", h.preview)
	mux.HandleFunc("POST /api/projects/{id}/tracker/import/start", h.start)
	mux.HandleFunc("POST /api/projects/{id}/tracker/import/cancel", h.cancel)
}

func (h *ImportHandler) reply(w http.ResponseWriter, code int, s app.ImportStatus, err error) {
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, code, importStatusView(s))
	case errors.Is(err, domain.ErrNotLocalTracker):
		httpx.WriteError(w, http.StatusConflict, "not_local_tracker", "the project does not use the built-in board")
	case errors.Is(err, domain.ErrImportUnlinked):
		httpx.WriteError(w, http.StatusConflict, "not_linked", "the project is not linked to a connected YouTrack project")
	case errors.Is(err, app.ErrSourceNotConnected):
		httpx.WriteError(w, http.StatusConflict, "source_not_connected", "YouTrack is not connected")
	case errors.Is(err, domain.ErrImportRunning):
		httpx.WriteError(w, http.StatusConflict, "import_running", "an import is already running")
	case errors.Is(err, domain.ErrImportNotReady):
		httpx.WriteError(w, http.StatusConflict, "import_not_ready", "preview the import first")
	case errors.Is(err, domain.ErrImportNotRunning):
		httpx.WriteError(w, http.StatusConflict, "import_not_running", "no import is running")
	default:
		h.Errors.fail(w, err)
	}
}

func (h *ImportHandler) allow(w http.ResponseWriter, userID string) bool {
	if h.Limiter == nil || h.Limiter.Allow(userID) {
		return true
	}
	httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many import requests; try again later")
	return false
}

func (h *ImportHandler) status(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	s, err := h.Imports.Status(r.Context(), a, r.PathValue("id"))
	h.reply(w, http.StatusOK, s, err)
}

func (h *ImportHandler) preview(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok || !h.allow(w, a.UserID) {
		return
	}
	s, err := h.Imports.Preview(r.Context(), a, r.PathValue("id"))
	h.reply(w, http.StatusAccepted, s, err)
}

func (h *ImportHandler) start(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok || !h.allow(w, a.UserID) {
		return
	}
	var in StartImportRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	s, err := h.Imports.Start(r.Context(), a, r.PathValue("id"), in.ImportID, in.StateColumns)
	h.reply(w, http.StatusAccepted, s, err)
}

func (h *ImportHandler) cancel(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	s, err := h.Imports.Cancel(r.Context(), a, r.PathValue("id"))
	h.reply(w, http.StatusOK, s, err)
}

func importStatusView(s app.ImportStatus) ImportStatusView {
	out := ImportStatusView{Available: s.Available, Reason: s.Reason, SourceProject: s.Source.Key}
	i := s.Import
	if i == nil {
		return out
	}
	n, t := s.Counts.Status, i.Totals
	v := ImportView{ID: i.ID, State: string(i.State), SourceProject: i.Source.Key,
		CanContinue: i.State == domain.ImportFailed && i.Resume != "", Error: i.ErrorCode, Truncated: i.Truncated,
		Counts: ImportCountsView{Pending: n[domain.ItemPending], Imported: n[domain.ItemImported],
			Existing: n[domain.ItemExisting], Deleted: n[domain.ItemDeleted], Skipped: n[domain.ItemSkipped],
			Attachments: s.Counts.Attachments, Comments: t.Comments, CommentsSkipped: t.CommentsSkipped,
			LabelsSkipped: t.LabelsSkipped, TextsCut: t.TextsCut, Links: t.Links, LinksSkipped: t.LinksSkipped},
		States: make([]ImportStateView, 0, len(s.States)), Skipped: make([]ImportSkippedView, 0, len(s.Skipped)),
		CreatedAt: i.CreatedAt, FinishedAt: i.FinishedAt}
	c := &v.Counts
	c.Found = c.Pending + c.Imported + c.Existing + c.Deleted + c.Skipped
	for _, st := range s.States {
		v.States = append(v.States, ImportStateView(st))
	}
	for _, it := range s.Skipped {
		v.Skipped = append(v.Skipped, ImportSkippedView{Key: it.ExternalKey, Reason: it.Reason})
	}
	out.Import = &v
	return out
}
