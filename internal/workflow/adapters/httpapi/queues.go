package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// QueuesHandler serves GET /api/agent-queues (KIN-243, RFC KB KIN-A-34 §5): what each runner and AI CLI works on,
// the queued work in the order the scheduler starts it, why it waits, and an ETA estimate. Read-only; the Owner sees
// every project, a member their projects. There is no event stream: the UI polls (every 5 s while visible).
type QueuesHandler struct {
	Queues *app.Queues
	Logger *slog.Logger
}

// AgentQueuesView is GET /api/agent-queues.
type AgentQueuesView struct {
	GeneratedAt time.Time         `json:"generatedAt"`
	Paused      bool              `json:"paused"` // maintenance mode: nothing starts
	Runners     []RunnerQueueView `json:"runners"`
	Agents      []AgentQueueView  `json:"agents"`
	Running     []QueueItemView   `json:"running"`
	Queue       []QueueItemView   `json:"queue"` // start order (position 1..n), then held items (position 0)
	Truncated   bool              `json:"truncated"`
}

// RunnerQueueView is one runner's work.
type RunnerQueueView struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Availability string          `json:"availability"` // online | offline | disabled | pending | revoked
	MaxParallel  int             `json:"maxParallel"`  // 0 = no limit
	Busy         int             `json:"busy"`         // running items: every project's for the Owner, visible ones for a member
	Running      []QueueItemView `json:"running"`
	Queued       []QueueItemView `json:"queued"`
}

// AgentQueueView is one AI CLI's work.
type AgentQueueView struct {
	Agent   string          `json:"agent"`
	Running []QueueItemView `json:"running"`
	Queued  []QueueItemView `json:"queued"`
}

// QueueItemView is one piece of agent work.
type QueueItemView struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"` // planning | step | task | held
	TaskID          string     `json:"taskId"`
	TaskTitle       string     `json:"taskTitle"`
	ProjectID       string     `json:"projectId"`
	Issue           *IssueRef  `json:"issue,omitempty"`    // the task's card or YouTrack issue
	Pinned          bool       `json:"pinned,omitempty"`   // pinned to the head of the start order (KIN-538)
	Paused          bool       `json:"paused,omitempty"`   // a person paused the task (KIN-533, KIN-544)
	CanStop         bool       `json:"canStop"`            // the caller may pause and resume the task (KIN-544)
	CanWork         bool       `json:"canWork"`            // the caller may interrupt it
	Priority        string     `json:"priority,omitempty"` // the card's: critical | high | normal | low; absent without a card (queued as normal)
	StepKey         string     `json:"stepKey,omitempty"`
	StepTitle       string     `json:"stepTitle,omitempty"`
	Phase           string     `json:"phase,omitempty"` // plan | implement | review | publish
	Agent           string     `json:"agent,omitempty"`
	Status          string     `json:"status"`   // running | next | waiting
	Position        int        `json:"position"` // 1-based start order; 0 running or held
	RunnerID        string     `json:"runnerId,omitempty"`
	PinnedRunner    string     `json:"pinnedRunner,omitempty"`
	EligibleRunners []string   `json:"eligibleRunners"`
	WaitReason      string     `json:"waitReason,omitempty"`
	WaitDetail      string     `json:"waitDetail,omitempty"`
	Since           time.Time  `json:"since"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	ElapsedMs       int64      `json:"elapsedMs"`
	ETA             *ETAView   `json:"eta"` // null: no estimate
}

// ETAView is an estimate from the median agent time of the phase and CLI (estimate is always true).
type ETAView struct {
	Estimate   bool  `json:"estimate"`
	StartInMs  int64 `json:"startInMs"`
	FinishInMs int64 `json:"finishInMs"`
	MedianMs   int64 `json:"medianMs"`
	Samples    int   `json:"samples"`
}

// Register adds the route.
func (h *QueuesHandler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/agent-queues", h.get)
}

func (h *QueuesHandler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	q, err := h.Queues.Snapshot(r.Context(), p)
	if err != nil {
		logger := h.Logger
		if logger == nil {
			logger = slog.New(slog.DiscardHandler)
		}
		logger.Error("agent queues API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, agentQueuesView(q))
}

func agentQueuesView(q app.AgentQueues) AgentQueuesView {
	out := AgentQueuesView{GeneratedAt: q.GeneratedAt, Paused: q.Paused, Runners: []RunnerQueueView{},
		Agents: []AgentQueueView{}, Running: queueItems(q.Running), Queue: queueItems(q.Queue), Truncated: q.Truncated}
	for _, r := range q.Runners {
		out.Runners = append(out.Runners, RunnerQueueView{ID: r.Runner.ID, Name: r.Runner.Name,
			Availability: string(r.Runner.Availability), MaxParallel: r.Runner.MaxParallel, Busy: r.Busy,
			Running: queueItems(r.Running), Queued: queueItems(r.Queued)})
	}
	for _, a := range q.Agents {
		out.Agents = append(out.Agents, AgentQueueView{Agent: a.Agent, Running: queueItems(a.Running),
			Queued: queueItems(a.Queued)})
	}
	return out
}

func queueItems(items []app.QueueItem) []QueueItemView {
	out := make([]QueueItemView, 0, len(items))
	for _, it := range items {
		v := QueueItemView{ID: it.ID, Kind: it.Kind, TaskID: it.TaskID, TaskTitle: it.TaskTitle, ProjectID: it.ProjectID,
			Issue: issueRef(it.Issue), Priority: string(it.Priority), Pinned: it.Pinned, Paused: it.Paused, CanStop: it.CanStop, CanWork: it.CanWork,
			StepKey: it.StepKey, StepTitle: it.StepTitle, Phase: it.Phase, Agent: it.Agent, Status: it.Status,
			Position: it.Position, RunnerID: it.RunnerID, PinnedRunner: it.PinnedRunner,
			EligibleRunners: append([]string{}, it.EligibleRunners...), WaitReason: string(it.Wait),
			WaitDetail: it.WaitDetail, Since: it.Since.UTC(), ElapsedMs: it.Elapsed.Milliseconds()}
		if it.StartedAt != nil {
			at := it.StartedAt.UTC()
			v.StartedAt = &at
		}
		if e := it.ETA; e != nil {
			v.ETA = &ETAView{Estimate: true, StartInMs: e.StartIn.Milliseconds(), FinishInMs: e.FinishIn.Milliseconds(),
				MedianMs: e.Median.Milliseconds(), Samples: e.Samples}
		}
		out = append(out, v)
	}
	return out
}
