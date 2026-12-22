// Package httpapi exposes the Overview dashboard (KIN-158): GET /api/overview?period=7d|30d, read-only and scoped
// to the projects the caller may see.
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/insights/app"
	"github.com/tr1gl1de/kindevai/internal/insights/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Handler serves the overview API.
type Handler struct {
	Service *app.Service
	Logger  *slog.Logger
}

// TrendView is a value in the current and the previous period.
type TrendView struct {
	Current  int64 `json:"current"`
	Previous int64 `json:"previous"`
}

// NullableTrendView is a value that may be missing in either period (no merge, no lead time).
type NullableTrendView struct {
	Current  *int64 `json:"current"`
	Previous *int64 `json:"previous"`
}

// RunnersView are the approved runners and how many are online.
type RunnersView struct {
	Online int `json:"online"`
	Total  int `json:"total"`
}

// StateCountView is the number of tasks in one state.
type StateCountView struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

// DayView is the agent time of one UTC day.
type DayView struct {
	Day     string `json:"day"` // YYYY-MM-DD
	Seconds int64  `json:"seconds"`
}

// ActivityView is an entry of the recent activity feed.
type ActivityView struct {
	Kind       string    `json:"kind"`
	At         time.Time `json:"at"`
	ProjectID  string    `json:"projectId"`
	TaskID     string    `json:"taskId"`
	TaskTitle  string    `json:"taskTitle"`
	URL        string    `json:"url,omitempty"`
	Number     int       `json:"number,omitempty"`
	Repository string    `json:"repository,omitempty"`
	ApprovalID string    `json:"approvalId,omitempty"`
	Scope      string    `json:"scope,omitempty"`
	Decision   string    `json:"decision,omitempty"`
}

// OverviewView is the response of GET /api/overview.
type OverviewView struct {
	Period            string            `json:"period"`
	From              time.Time         `json:"from"`
	To                time.Time         `json:"to"`
	Projects          int               `json:"projects"`
	TasksCompleted    TrendView         `json:"tasksCompleted"`
	PRsMerged         TrendView         `json:"prsMerged"`
	AgentSeconds      TrendView         `json:"agentSeconds"`
	LeadTimeSeconds   NullableTrendView `json:"leadTimeSeconds"`
	ApprovalsWaiting  int               `json:"approvalsWaiting"`
	OpenAlerts        int               `json:"openAlerts"`
	Runners           *RunnersView      `json:"runners"` // null for users other than the Owner
	TasksByState      []StateCountView  `json:"tasksByState"`
	AgentSecondsByDay []DayView         `json:"agentSecondsByDay"`
	Activity          []ActivityView    `json:"activity"`
}

// Register mounts the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/overview", h.overview)
	mux.HandleFunc("GET /api/overview/news", h.news)
}

// NewsTaskView is a task that finished or failed.
type NewsTaskView struct {
	TaskID    string    `json:"taskId"`
	ProjectID string    `json:"projectId"`
	TaskTitle string    `json:"taskTitle"`
	At        time.Time `json:"at"`
}

// NewsListView is the newest tasks of one kind; more says there are others than those listed.
type NewsListView struct {
	Tasks []NewsTaskView `json:"tasks"`
	More  bool           `json:"more"`
}

// NewsView is the response of GET /api/overview/news (KIN-584): what ended since the caller's last visit, which the
// client remembers. Without since (a first visit) it only tells the server's time.
type NewsView struct {
	Now      time.Time    `json:"now"`
	Since    *time.Time   `json:"since"`
	Clamped  bool         `json:"clamped"`
	Finished NewsListView `json:"finished"`
	Failed   NewsListView `json:"failed"`
}

func (h *Handler) news(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	var since *time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "since_invalid", Field: "since"})
			return
		}
		since = &t
	}
	n, err := h.Service.News(r.Context(), p, since)
	if err != nil {
		h.logger().Error("overview news API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, NewsView{Now: n.Now, Since: n.Since, Clamped: n.Clamped,
		Finished: newsList(n.Finished), Failed: newsList(n.Failed)})
}

func newsList(l app.NewsList) NewsListView {
	out := NewsListView{Tasks: make([]NewsTaskView, 0, len(l.Tasks)), More: l.More}
	for _, t := range l.Tasks {
		out.Tasks = append(out.Tasks, NewsTaskView{TaskID: t.TaskID, ProjectID: t.ProjectID, TaskTitle: t.TaskTitle, At: t.At})
	}
	return out
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok { // the identity middleware already rejects anonymous calls; defence in depth
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	period, err := domain.ParsePeriod(r.URL.Query().Get("period"))
	if errors.Is(err, domain.ErrInvalidPeriod) {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "period_invalid", Field: "period"})
		return
	}
	v, err := h.Service.Overview(r.Context(), p, period)
	if err != nil {
		h.logger().Error("overview API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, view(v))
}

func seconds(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	s := int64(d.Round(time.Second) / time.Second)
	return &s
}

func view(v app.View) OverviewView {
	s := v.Summary
	out := OverviewView{
		Period: string(v.Window.Period), From: v.Window.From, To: v.Window.To, Projects: v.Projects,
		TasksCompleted:    TrendView(s.TasksCompleted),
		PRsMerged:         TrendView(s.PRsMerged),
		AgentSeconds:      TrendView{Current: s.AgentTime.Current / int64(time.Second), Previous: s.AgentTime.Previous / int64(time.Second)},
		LeadTimeSeconds:   NullableTrendView{Current: seconds(s.LeadTime.Current), Previous: seconds(s.LeadTime.Previous)},
		ApprovalsWaiting:  v.ApprovalsWaiting,
		OpenAlerts:        v.OpenAlerts,
		TasksByState:      make([]StateCountView, 0, len(v.TasksByState)),
		AgentSecondsByDay: make([]DayView, 0, len(s.AgentTimeByDay)),
		Activity:          make([]ActivityView, 0, len(v.Activity)),
	}
	if v.Runners != nil {
		out.Runners = &RunnersView{Online: v.Runners.Online, Total: v.Runners.Total}
	}
	for _, c := range v.TasksByState {
		out.TasksByState = append(out.TasksByState, StateCountView{State: c.State, Count: c.Count})
	}
	for _, d := range s.AgentTimeByDay {
		out.AgentSecondsByDay = append(out.AgentSecondsByDay, DayView{Day: d.Day.Format(time.DateOnly), Seconds: int64(d.Total / time.Second)})
	}
	for _, a := range v.Activity {
		out.Activity = append(out.Activity, ActivityView{Kind: string(a.Kind), At: a.At, ProjectID: a.ProjectID,
			TaskID: a.TaskID, TaskTitle: a.TaskTitle, URL: a.URL, Number: a.Number, Repository: a.Repository,
			ApprovalID: a.ApprovalID, Scope: a.Scope, Decision: a.Decision})
	}
	return out
}
