package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

// BlockersHandler serves GET /api/blockers (KIN-244, RFC KB KIN-A-34 §4, §7): who and where blocks which task, in the
// projects the caller sees. Read-only; the UI polls it.
type BlockersHandler struct {
	Blockers *app.Blockers
	Handler  *Handler // error mapping and logging
}

// BlockerWhoView is who can lift a blocker.
type BlockerWhoView struct {
	Kind  string `json:"kind"` // owner | role | user | agent | issue | system
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

// BlockerIssueView is a card a dependency names.
type BlockerIssueView struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Href  string `json:"href"`
}

// BlockerRootView is the card at the far end of a chain of dependencies.
type BlockerRootView struct {
	BlockerIssueView
	Who  BlockerWhoView `json:"who"`
	Kind string         `json:"kind,omitempty"` // its own blocker's kind; absent: just unfinished
}

// BlockerView is one blocker of a task or card.
type BlockerView struct {
	ID          string            `json:"id"` // stable while the same thing holds the task
	Kind        string            `json:"kind"`
	ProjectID   string            `json:"projectId"`
	ProjectName string            `json:"projectName"`
	Title       string            `json:"title"` // the blocked card's or task's
	Issue       *IssueRefView     `json:"issue,omitempty"`
	TaskID      string            `json:"taskId,omitempty"`
	TaskState   string            `json:"taskState,omitempty"`
	StepKey     string            `json:"stepKey,omitempty"`
	StepTitle   string            `json:"stepTitle,omitempty"`
	Priority    string            `json:"priority,omitempty"` // a local card's
	Since       time.Time         `json:"since"`
	Who         BlockerWhoView    `json:"who"`
	Action      string            `json:"action"`
	Where       BlockerWhereView  `json:"where"`
	Detail      string            `json:"detail,omitempty"` // English text of the platform, GitHub or the card's note
	Agent       string            `json:"agent,omitempty"`
	RunnerID    string            `json:"runnerId,omitempty"`
	RetryAt     *time.Time        `json:"retryAt,omitempty"`
	BlockedBy   *BlockerIssueView `json:"blockedBy,omitempty"`
	Chain       []string          `json:"chain,omitempty"` // keys from blockedBy to the root
	ChainLength int               `json:"chainLength,omitempty"`
	Root        *BlockerRootView  `json:"root,omitempty"`
	Impact      int               `json:"impact"`     // tasks it holds up, the blocked one included
	Actionable  bool              `json:"actionable"` // it waits for the caller
	Mine        bool              `json:"mine"`       // actionable, or the blocked card is the caller's
	// MissingTools (no_runner, KIN-405): known tool names no runner of the project has; LackingRunners: its online
	// runners without some of them (the name only for the Owner).
	MissingTools   []string            `json:"missingTools,omitempty"`
	LackingRunners []BlockerRunnerView `json:"lackingRunners,omitempty"`
	// SDK (sdk_install_failed): the SDK the runner runnerId could not install by itself and the fixed failure code,
	// which says what the Owner fixes.
	SDK *BlockerSDKView `json:"sdk,omitempty"`
}

// BlockerSDKView is a failed SDK install. name: go | node, or "" when the runner named none; version: strict X.Y.Z or
// ""; code: disabled | platform | version | source | network_profile | proxy | download | verification | package |
// no_space | directory | does_not_run | interrupted | timeout | internal.
type BlockerSDKView struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Code    string `json:"code"`
}

// BlockerRunnerView is a runner without some of the tools a step needs; os and wsl choose the install hint.
type BlockerRunnerView struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Missing []string `json:"missing"`
	OS      string   `json:"os,omitempty"`
	WSL     bool     `json:"wsl,omitempty"`
}

// BlockerWhereView is the page to act on.
type BlockerWhereView struct {
	Href string `json:"href"`
}

// BlockersView is GET /api/blockers.
type BlockersView struct {
	GeneratedAt time.Time          `json:"generatedAt"`
	Blockers    []BlockerView      `json:"blockers"`
	Summary     BlockerSummaryView `json:"summary"`
	Truncated   bool               `json:"truncated"`
}

// BlockerSummaryView counts the blockers in scope before the mine, kind and who filters.
type BlockerSummaryView struct {
	Total  int            `json:"total"`
	Mine   int            `json:"mine"`
	ByKind map[string]int `json:"byKind"`
	ByWho  map[string]int `json:"byWho"`
}

// Register mounts the route.
func (h *BlockersHandler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/blockers", h.list)
}

func (h *BlockersHandler) list(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := app.BlockerQuery{ProjectID: q.Get("projectId"), IssueKey: strings.TrimSpace(q.Get("issue")),
		TaskID: q.Get("taskId"), Who: q.Get("who"), Sort: q.Get("sort"), Mine: q.Get("mine") == "1" || q.Get("mine") == "true"}
	for _, v := range q["kind"] {
		for k := range strings.SplitSeq(v, ",") {
			if k != "" {
				query.Kinds = append(query.Kinds, app.BlockerKind(k))
			}
		}
	}
	l, err := h.Blockers.List(r.Context(), a, query)
	if err != nil {
		h.Handler.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, blockersView(l))
}

func whoView(w app.BlockerWho) BlockerWhoView { return BlockerWhoView(w) }

func blockerIssueView(i app.BlockerIssue) BlockerIssueView {
	return BlockerIssueView{Key: i.Key, Title: i.Title, Href: "/issues/" + i.Key}
}

func blockersView(l app.BlockerList) BlockersView {
	out := BlockersView{GeneratedAt: l.GeneratedAt, Blockers: make([]BlockerView, 0, len(l.Blockers)), Truncated: l.Truncated,
		Summary: BlockerSummaryView{Total: l.Summary.Total, Mine: l.Summary.Mine, ByKind: map[string]int{},
			ByWho: map[string]int{}}}
	for k, n := range l.Summary.ByKind {
		out.Summary.ByKind[string(k)] = n
	}
	for k, n := range l.Summary.ByWho {
		out.Summary.ByWho[k] = n
	}
	for _, b := range l.Blockers {
		v := BlockerView{ID: b.ID, Kind: string(b.Kind), ProjectID: b.ProjectID, ProjectName: b.ProjectName, Title: b.Title,
			TaskID: b.TaskID, TaskState: b.TaskState, StepKey: b.StepKey, StepTitle: b.StepTitle, Priority: string(b.Priority),
			Since: b.Since.UTC(), Who: whoView(b.Who), Action: string(b.Action), Where: BlockerWhereView{Href: b.Href},
			Detail: b.Detail, Agent: b.Agent, RunnerID: b.RunnerID, Chain: b.Chain, ChainLength: b.ChainLength,
			Impact: b.Impact, Actionable: b.Actionable, Mine: b.Mine}
		if b.IssueKey != "" {
			v.Issue = &IssueRefView{Provider: b.IssueProvider, Key: b.IssueKey}
			if b.IssueProvider == "local" {
				v.Issue.Href = "/issues/" + b.IssueKey
			}
		}
		v.MissingTools = b.MissingTools
		if b.SDK != nil {
			v.SDK = &BlockerSDKView{Name: b.SDK.Name, Version: b.SDK.Version, Code: b.SDK.Code}
		}
		for _, r := range b.LackingRunners {
			v.LackingRunners = append(v.LackingRunners, BlockerRunnerView(r))
		}
		if b.RetryAt != nil {
			at := b.RetryAt.UTC()
			v.RetryAt = &at
		}
		if b.BlockedBy != nil {
			by := blockerIssueView(*b.BlockedBy)
			v.BlockedBy = &by
		}
		if b.Root != nil {
			v.Root = &BlockerRootView{BlockerIssueView: blockerIssueView(b.Root.BlockerIssue), Who: whoView(b.Root.Who),
				Kind: string(b.Root.Kind)}
		}
		out.Blockers = append(out.Blockers, v)
	}
	return out
}

// cardBlockers is what a board card shows: no links or details, which depend on the viewer.
func cardBlockers(bs []app.Blocker) []CardBlockerView {
	out := make([]CardBlockerView, 0, len(bs))
	for _, b := range bs {
		v := CardBlockerView{Kind: string(b.Kind), Since: b.Since.UTC(), Who: whoView(b.Who), Action: string(b.Action)}
		if b.BlockedBy != nil {
			v.BlockedBy = b.BlockedBy.Key
		}
		out = append(out, v)
	}
	return out
}
