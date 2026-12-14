package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// "Members may start agents" (KIN-384): /api/projects/{id}/member-starts (the Owner and project admins read it, only the
// Owner changes it) and the Owner's notice about projects from before the setting. Turning it on needs a fresh step-up,
// turning it off or closing the notice does not.

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// MemberStartsScope is the step-up scope of turning it on in one project.
func MemberStartsScope(projectID string) string { return "member_starts:" + projectID }

// MemberStartsNoticeScope is the step-up scope of turning it on in exactly these projects of the notice.
func MemberStartsNoticeScope(projectIDs []string) string {
	ids := slices.Clone(projectIDs)
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(strings.Join(slices.Compact(ids), "\n")))
	return "member_starts_notice:" + hex.EncodeToString(sum[:])
}

// MaxNoticeProjects bounds one answer to the notice.
const MaxNoticeProjects = 500

// MemberStartsView is the setting; decided is false, and setAt null, in a project nobody decided about.
type MemberStartsView struct {
	Enabled bool       `json:"enabled"`
	Decided bool       `json:"decided"`
	SetBy   string     `json:"setBy"`
	SetAt   *time.Time `json:"setAt"`
	CanEdit bool       `json:"canEdit"`
}

// MemberStartsRequest is the body of PUT.
type MemberStartsRequest struct {
	Enabled bool `json:"enabled"`
}

// NoticeProject is a project of the notice.
type NoticeProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MemberStartsNotice is GET /api/member-starts/notice: no projects, no notice.
type MemberStartsNotice struct {
	Projects []NoticeProject `json:"projects"`
}

// MemberStartsAnswer is the body of POST /api/member-starts/notice: allow it in the named projects, or close the notice.
type MemberStartsAnswer struct {
	Projects []string `json:"projects"`
	Allow    bool     `json:"allow"`
}

func (h *Handler) writeMemberStarts(w http.ResponseWriter, r *http.Request, a domain.Actor, id string) {
	m, err := h.Service.MemberStarts(r.Context(), a, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	v := MemberStartsView{Enabled: m.Allowed(), Decided: m.Decided, SetBy: m.By, CanEdit: a.Owner}
	if m.Decided && !m.At.IsZero() {
		v.SetAt = &m.At
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (h *Handler) memberStarts(w http.ResponseWriter, r *http.Request) {
	if a, ok := actor(w, r); ok {
		h.writeMemberStarts(w, r, a, r.PathValue("id"))
	}
}

// confirmed runs next after a fresh step-up for scope, if the caller may decide for the projects at all.
func (h *Handler) confirmed(w http.ResponseWriter, r *http.Request, a domain.Actor, ids []string, scope string, next http.HandlerFunc) {
	if err := h.Service.CheckMemberStarts(r.Context(), a, ids); err != nil { // before the step-up: a refusal keeps the grant
		h.fail(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return scope }, next).ServeHTTP(w, r)
}

func (h *Handler) setMemberStarts(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in MemberStartsRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	set := func(w http.ResponseWriter, r *http.Request) {
		if err := h.Service.SetMemberStarts(r.Context(), a, []string{id}, in.Enabled); err != nil {
			h.fail(w, err)
			return
		}
		h.writeMemberStarts(w, r, a, id)
	}
	if !in.Enabled {
		set(w, r)
		return
	}
	h.confirmed(w, r, a, []string{id}, MemberStartsScope(id), set)
}

func (h *Handler) memberStartsNotice(w http.ResponseWriter, r *http.Request) {
	if a, ok := actor(w, r); ok {
		h.writeNotice(w, r, a)
	}
}

func (h *Handler) writeNotice(w http.ResponseWriter, r *http.Request, a domain.Actor) {
	ps, err := h.Service.MemberStartsNotice(r.Context(), a)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := MemberStartsNotice{Projects: make([]NoticeProject, 0, len(ps))}
	for _, p := range ps {
		out.Projects = append(out.Projects, NoticeProject{ID: p.ID, Name: string(p.Name)})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) answerMemberStartsNotice(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in MemberStartsAnswer
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if len(in.Projects) > MaxNoticeProjects {
		h.fail(w, &domain.ValidationError{Field: "projects", Code: "too_many"})
		return
	}
	answer := func(do func(context.Context, domain.Actor, []string) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if err := do(r.Context(), a, in.Projects); err != nil {
				h.fail(w, err)
				return
			}
			h.writeNotice(w, r, a)
		}
	}
	if !in.Allow {
		answer(h.Service.DismissMemberStartsNotice)(w, r)
		return
	}
	h.confirmed(w, r, a, in.Projects, MemberStartsNoticeScope(in.Projects), answer(h.Service.AllowFromNotice))
}
