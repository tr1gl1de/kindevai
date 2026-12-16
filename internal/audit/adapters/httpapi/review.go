package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// ReviewHandler serves the Owner's security review after recovery (KIN-199):
//
//	GET  /api/audit/review?since=<RFC 3339>  objects created since then (default: 7 days) and other changes
//	POST /api/audit/review/revoke            {items:[{type,id}]} → {results:[{type,id,status}]}
//
// A revocation of more than one item ("revoke all") needs a step-up of scope review:revoke_all; one item needs the
// step-up its own page asks for (app.RevokeOneScope, KIN-445), none for a share link.
type ReviewHandler struct {
	Service *app.ReviewService
	StepUp  StepUpFunc // nil: every guarded revocation is refused (fail closed)
	Handler *Handler   // shares fail() and the logger
}

// ReviewItemView is one object created in the window.
type ReviewItemView struct {
	Type      string            `json:"type"`
	ID        string            `json:"id"`
	Label     string            `json:"label"`
	CreatedAt time.Time         `json:"createdAt"`
	Creator   ActorView         `json:"creator"`
	ProjectID string            `json:"projectId,omitempty"`
	Details   map[string]string `json:"details,omitempty"`
	State     string            `json:"state"` // active | inactive | protected
}

// ReviewView is the body of GET /api/audit/review.
type ReviewView struct {
	Since     time.Time        `json:"since"`
	Items     []ReviewItemView `json:"items"`
	Changes   []EventView      `json:"changes"`
	Truncated bool             `json:"truncated"`
}

// ReviewRefView names one item.
type ReviewRefView struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// RevokeRequest is the body of POST /api/audit/review/revoke.
type RevokeRequest struct {
	Items []ReviewRefView `json:"items"`
}

// RevokeResultView is the outcome for one item: revoked | inactive | protected | failed.
type RevokeResultView struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Status string `json:"status"`
}

// Register mounts the routes.
func (h *ReviewHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/audit/review", h.review)
	mux.HandleFunc("POST /api/audit/review/revoke", h.revoke)
}

func (h *ReviewHandler) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrInvalidReview) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_review", err.Error())
		return
	}
	h.Handler.fail(w, err)
}

func eventView(e domain.Event) EventView {
	return EventView{ID: e.ID, At: e.At, Kind: string(e.Kind), ProjectID: e.ProjectID, Subject: e.Subject, Details: e.Details,
		Actor: ActorView{Type: string(e.Actor.Type), ID: e.Actor.ID, Label: e.Actor.Label}}
}

func (h *ReviewHandler) review(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !p.Owner {
		h.fail(w, domain.ErrForbidden)
		return
	}
	var since time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			h.fail(w, errors.Join(domain.ErrInvalidReview, errors.New("since must be RFC 3339")))
			return
		}
		since = t
	}
	rv, err := h.Service.Review(r.Context(), p, since)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := ReviewView{Since: rv.Since, Items: make([]ReviewItemView, 0, len(rv.Items)),
		Changes: make([]EventView, 0, len(rv.Changes)), Truncated: rv.Truncated}
	for _, it := range rv.Items {
		out.Items = append(out.Items, ReviewItemView{Type: string(it.Type), ID: it.ID, Label: it.Label, CreatedAt: it.CreatedAt,
			Creator:   ActorView{Type: string(it.Creator.Type), ID: it.Creator.ID, Label: it.Creator.Label},
			ProjectID: it.ProjectID, Details: it.Details, State: string(it.State)})
	}
	for _, e := range rv.Changes {
		out.Changes = append(out.Changes, eventView(e))
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *ReviewHandler) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !p.Owner {
		h.fail(w, domain.ErrForbidden)
		return
	}
	var in RevokeRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	refs := make([]domain.ReviewRef, 0, len(in.Items))
	for _, it := range in.Items {
		ref, err := domain.NewReviewRef(it.Type, it.ID)
		if err != nil {
			h.fail(w, err)
			return
		}
		refs = append(refs, ref)
	}
	// Precondition checks run before a step-up grant is consumed, so a refused request does not use it up.
	if err := h.Service.ValidateRevoke(p, refs); err != nil {
		h.fail(w, err)
		return
	}
	do := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := h.Service.Revoke(r.Context(), p, refs)
		if err != nil {
			h.fail(w, err)
			return
		}
		out := make([]RevokeResultView, 0, len(res))
		for _, x := range res {
			out = append(out, RevokeResultView{Type: string(x.Type), ID: x.ID, Status: string(x.Status)})
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"results": out})
	})
	scope := app.ScopeReviewRevokeAll
	if len(refs) == 1 {
		if scope = app.RevokeOneScope(refs[0]); scope == "" {
			do(w, r)
			return
		}
	}
	if h.StepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_unavailable", "this revocation needs a step-up")
		return
	}
	h.StepUp(func(*http.Request) string { return scope }, do).ServeHTTP(w, r)
}
