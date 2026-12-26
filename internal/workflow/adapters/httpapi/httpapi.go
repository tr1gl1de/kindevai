// Package httpapi exposes the task API of the workflow context (KIN-23, KIN-25): the task list filtered by project
// and state with agent time, details of a task with its plan revision, latest execution, steps and attempts and
// their agent time, an attempt's recorded events in bounded pages and its workspace reports (KIN-70), creating a manual task, starting a mock run,
// cancelling and retrying. Members see their projects' tasks; the Owner and project admins manage them.
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Handler serves /api/tasks.
type Handler struct {
	Service *app.Service
	Logger  *slog.Logger
	// ShareLimiter bounds the requests to /s/ per client address (KIN-133); nil: no limit.
	ShareLimiter *ratelimit.Limiter
	// LiveLimiter bounds the polls of a chat turn's live answer per user (KIN-420); nil: no limit.
	LiveLimiter *ratelimit.Limiter
	// StepUp guards merging without CI (KIN-441); nil: refused.
	StepUp StepUpFunc
}

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// MergeWithoutCIScope is the step-up scope of merging task taskID without CI checks (KIN-441): sensitive, in the
// autonomy family.
func MergeWithoutCIScope(taskID string) string {
	return "merge_without_ci:" + stepupscope.Target(taskID)
}

// TaskView is a task in the list and the details.
type TaskView struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	Title         string    `json:"title"`
	YouTrackIssue string    `json:"youtrackIssue,omitempty"` // deprecated: read issue (kept for one release)
	Issue         *IssueRef `json:"issue,omitempty"`
	State         string    `json:"state"`
	BlockReason   string    `json:"blockReason,omitempty"` // runner | network | approval | cli_limit (BLOCKED only)
	Reason        string    `json:"reason,omitempty"`
	PlanRevision  int       `json:"planRevision"`
	Paused        bool      `json:"paused,omitempty"`     // a person paused it (KIN-533); only the detail read fills it
	Pinned        bool      `json:"pinned,omitempty"`     // pinned to the head of the start order (KIN-538); only the detail read fills it
	Repository    string    `json:"repository,omitempty"` // the one chosen for the task, where planning starts (KIN-325)
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// IssueRef is the tracker issue a task came from (KIN-240): provider youtrack or local and the issue's key.
type IssueRef struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	Href     string `json:"href,omitempty"`
}

func issueRef(r domain.IssueRef) *IssueRef {
	if r.IsZero() {
		return nil
	}
	return &IssueRef{Provider: string(r.Provider), Key: r.Key}
}

// AgentTimeView is a sum of agent time: milliseconds and none | running | complete | incomplete.
type AgentTimeView struct {
	Ms     int64  `json:"ms"`
	Status string `json:"status"`
}

func agentTimeView(t domain.AgentTime) AgentTimeView {
	return AgentTimeView{Ms: t.Total.Milliseconds(), Status: string(t.Status)}
}

// TimeView is a task's agent time and, separately, its calendar duration.
type TimeView struct {
	AgentMs     int64  `json:"agentMs"`
	AgentStatus string `json:"agentStatus"`
	CalendarMs  int64  `json:"calendarMs"`
	Running     bool   `json:"running"` // an execution runs: the calendar duration counts up to now
	Started     bool   `json:"started"` // the task has an execution
}

func timeView(t app.TaskTime) TimeView {
	return TimeView{AgentMs: t.Agent.Total.Milliseconds(), AgentStatus: string(t.Agent.Status),
		CalendarMs: t.Calendar.Milliseconds(), Running: t.Running, Started: t.Started}
}

// AttemptView is one runner launch of a step, with its agent and work period (runner clock).
type AttemptView struct {
	Number   int    `json:"number"`
	RunnerID string `json:"runnerId"`
	Fence    int64  `json:"fence"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
	// InterruptPending: the Owner interrupted the attempt and its runner has not stopped it yet (the mark is not an
	// error, so Error is empty then). Interrupted: the attempt ended at the Owner's interrupt (KIN-532).
	InterruptPending bool       `json:"interruptPending,omitempty"`
	Interrupted      bool       `json:"interrupted,omitempty"`
	StartedAt        time.Time  `json:"startedAt"`
	FinishedAt       *time.Time `json:"finishedAt"`
	Agent            string     `json:"agent,omitempty"`
	WorkStartedAt    *time.Time `json:"workStartedAt"`
	WorkEndedAt      *time.Time `json:"workEndedAt"`
	WorkStatus       string     `json:"workStatus"`
	WorkMs           int64      `json:"workMs"`
	// What the AI CLI reported (KIN-79): its native session, model, CLI version and usage; omitted for the mock
	// agent.
	Session    string     `json:"session,omitempty"`
	Model      string     `json:"model,omitempty"`
	CLIVersion string     `json:"cliVersion,omitempty"`
	Usage      *UsageView `json:"usage,omitempty"`
	// Rules are the files the CLI loaded as rules (KIN-437): the repository's and the runner machine's, by path and
	// hash, never their content; RulesMore counts those left out.
	Rules     []RuleFileView `json:"rules,omitempty"`
	RulesMore int            `json:"rulesMore,omitempty"`
	// MachineRulesHidden counts the runner machine's rule files left out for a viewer who does not manage the project.
	MachineRulesHidden int `json:"machineRulesHidden,omitempty"`
	// The review loop (KIN-35): the attempt's role and fix round, and an implementer's test evidence status
	// (passed, failed, missing, not_configured).
	Role       string `json:"role,omitempty"`
	Round      int    `json:"round"`
	TestStatus string `json:"testStatus,omitempty"`
}

// RuleFileView is a rule file of an attempt (KIN-437): source repository | machine, kind memory | rule | skill |
// settings | mcp.
type RuleFileView struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	Status string `json:"status,omitempty"` // "" applied; not_regular | too_large | over_limit
}

// ruleFilesView is an attempt's rule files as the viewer may see them: the runner machine's (names and hashes of the
// operator's own files) only for the Owner and the project's managers (KIN-437 review); hidden counts those left out.
func ruleFilesView(fs []domain.RuleFile, machine bool) (out []RuleFileView, hidden int) {
	for _, f := range fs {
		if f.Source == "machine" && !machine {
			hidden++
			continue
		}
		out = append(out, RuleFileView(f))
	}
	return out, hidden
}

// ReviewLoopView is a step's implementation and review loop (KIN-35): its phase, fix round, the runner holding its
// branch, the latest implementation's handoff artifact and the latest review's verdict.
type ReviewLoopView struct {
	Phase        string       `json:"phase"` // implement | review
	Round        int          `json:"round"`
	MaxRounds    int          `json:"maxRounds"`
	PinnedRunner string       `json:"pinnedRunner,omitempty"`
	Handoff      *HandoffView `json:"handoff"`
	Verdict      *VerdictView `json:"verdict"`
}

// HandoffView is an implementation's handoff artifact: the model's account (summary, documentation impact, open
// questions) and the runner's objective reports (base/head, changed files, test evidence).
type HandoffView struct {
	Attempt       int          `json:"attempt"`
	Agent         string       `json:"agent,omitempty"`
	Summary       string       `json:"summary"`
	Docs          []string     `json:"docs"`
	OpenQuestions []string     `json:"openQuestions"`
	BaseSHA       string       `json:"baseSha,omitempty"`
	HeadSHA       string       `json:"headSha,omitempty"`
	Files         []string     `json:"files"`
	FilesTotal    int          `json:"filesTotal"`
	TestStatus    string       `json:"testStatus"`
	Tests         *TestRunView `json:"tests"`
}

// TestRunView is the runner's test evidence.
type TestRunView struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	TimedOut   bool   `json:"timedOut"`
	DurationMs int64  `json:"durationMs"`
	Output     string `json:"output"`
}

// VerdictView is a reviewer's structured verdict.
type VerdictView struct {
	Attempt  int              `json:"attempt"`
	Agent    string           `json:"agent,omitempty"`
	Round    int              `json:"round"`
	Verdict  string           `json:"verdict"`
	Summary  string           `json:"summary"`
	Findings []domain.Finding `json:"findings"`
}

func reviewLoopView(s domain.Step) *ReviewLoopView {
	if !s.Review {
		return nil
	}
	v := &ReviewLoopView{Phase: "implement", Round: s.Round, MaxRounds: domain.MaxFixRounds, PinnedRunner: s.PinnedRunner}
	switch s.Phase {
	case domain.PhaseReview:
		v.Phase = "review"
	case domain.PhasePublish: // KIN-36: pushing the approved work
		v.Phase = "publish"
	}
	if a, ok := s.LastImplementation(); ok {
		h := domain.ParseHandoff(a.Report.Result)
		v.Handoff = &HandoffView{Attempt: a.Number, Agent: a.Agent, Summary: h.Summary, Docs: orEmpty(h.Docs),
			OpenQuestions: orEmpty(h.OpenQuestions), BaseSHA: a.BaseSHA, HeadSHA: a.HeadSHA, Files: plaintext.ShownPaths(a.Files),
			FilesTotal: a.FilesTotal, TestStatus: a.TestStatus()}
		if t := a.Tests; t != nil {
			v.Handoff.Tests = &TestRunView{Command: t.Command, ExitCode: t.ExitCode, TimedOut: t.TimedOut,
				DurationMs: t.DurationMS, Output: t.Output}
		}
	}
	if a, r, ok := s.LastReview(); ok {
		f := r.Findings
		if f == nil {
			f = []domain.Finding{}
		}
		v.Verdict = &VerdictView{Attempt: a.Number, Agent: a.Agent, Round: a.Round, Verdict: string(r.Verdict),
			Summary: r.Summary, Findings: f}
	}
	return v
}

// UsageView is AI CLI usage: tokens, cost in USD (0 when the CLI reports none, e.g. Codex) and turns.
type UsageView struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
	Turns            int     `json:"turns"`
}

func usageView(u domain.AgentUsage) *UsageView {
	if u == (domain.AgentUsage{}) {
		return nil
	}
	return &UsageView{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens, CostUSD: u.CostUSD, Turns: u.Turns}
}

// StepView is one step of an execution.
type StepView struct {
	ID         string        `json:"id"`
	Key        string        `json:"key"`
	Title      string        `json:"title"`
	Repository string        `json:"repository"`
	DependsOn  []string      `json:"dependsOn"`
	State      string        `json:"state"`
	WaitReason string        `json:"waitReason,omitempty"`
	Reason     string        `json:"reason,omitempty"`
	RunnerID   string        `json:"runnerId,omitempty"`
	Fence      int64         `json:"fence"`
	Attempts   []AttemptView `json:"attempts"`
	AgentTime  AgentTimeView `json:"agentTime"`
	// Review is the step's implementation and review loop (KIN-35); null outside it.
	Review *ReviewLoopView `json:"review"`
	// Report is the agent's account of the step for the person (KIN-390): untrusted text, "" before one.
	Report string `json:"report"`
}

// ExecutionView is a run of a plan revision.
type ExecutionView struct {
	ID           string        `json:"id"`
	PlanRevision int           `json:"planRevision"`
	PlanHash     string        `json:"planHash"`
	State        string        `json:"state"`
	Reason       string        `json:"reason,omitempty"`
	CreatedAt    time.Time     `json:"createdAt"`
	FinishedAt   *time.Time    `json:"finishedAt"`
	Steps        []StepView    `json:"steps"`
	AgentTime    AgentTimeView `json:"agentTime"`
	Usage        *UsageView    `json:"usage,omitempty"` // the AI CLI usage of all attempts (KIN-79)
	// Summary is the task's summary for the person: the steps' reports (KIN-390); untrusted text, "" before one.
	Summary string `json:"summary"`
}

// RevisionView is the task's current plan revision: the DAG of steps and the plan's declared impact (KIN-34).
type RevisionView struct {
	Number      int            `json:"number"`
	Hash        string         `json:"hash"`
	Risk        string         `json:"risk"`
	Summary     string         `json:"summary"`
	MaxParallel int            `json:"maxParallel"`
	Steps       []PlanStepView `json:"steps"`
	Contracts   []string       `json:"contracts"`
	Migrations  []string       `json:"migrations"`
	Tests       []string       `json:"tests"`
	Docs        []string       `json:"docs"`
	// Repositories the steps change, in the order of the steps, with the planner's reason ("" when it gave none) (KIN-325).
	Repositories []PlanRepositoryView `json:"repositories"`
	// DroppedCapabilities are the capabilities the platform removed from the planner's steps (KIN-405): no runner
	// reports them.
	DroppedCapabilities []DroppedCapabilityView `json:"droppedCapabilities"`
	CreatedBy           string                  `json:"createdBy"`
	CreatedAt           time.Time               `json:"createdAt"`
}

// PlanRepositoryView is a repository the plan changes.
type PlanRepositoryView struct {
	Repository string `json:"repository"`
	Why        string `json:"why,omitempty"`
}

// DroppedCapabilityView is a capability the platform removed from a step.
type DroppedCapabilityView struct {
	Step       string `json:"step"`
	Capability string `json:"capability"`
}

// PlanStepView is one step of a plan revision.
type PlanStepView struct {
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Repository   string   `json:"repository"`
	Role         string   `json:"role"`
	Scope        []string `json:"scope"`
	DependsOn    []string `json:"dependsOn"`
	Capabilities []string `json:"capabilities"`
	Reads        []string `json:"reads"` // other repositories the step looks at (KIN-329)
}

// PlanningView is the task's latest planner run (KIN-34). The context package's text is not served: only which
// parts it had.
type PlanningView struct {
	ID          string     `json:"id"`
	State       string     `json:"state"`
	StepID      string     `json:"stepId"`  // the attempts' step id: their events and workspace reports
	Attempt     int64      `json:"attempt"` // the current or last attempt (fence); 0 before the first
	Used        int        `json:"used"`    // attempts that gave no plan
	MaxAttempts int        `json:"maxAttempts"`
	Agent       string     `json:"agent,omitempty"`
	Model       string     `json:"model,omitempty"`
	RunnerID    string     `json:"runnerId,omitempty"`
	HasSession  bool       `json:"hasSession"` // the plan chat (KIN-43) can continue the planner's session
	WaitReason  string     `json:"waitReason,omitempty"`
	WaitDetail  string     `json:"waitDetail,omitempty"`
	NotBefore   *time.Time `json:"notBefore"`
	Feedback    string     `json:"feedback,omitempty"` // why the last answer was refused
	Reason      string     `json:"reason,omitempty"`
	Revision    int        `json:"revision"`
	IssueText   bool       `json:"issueText"`
	Articles    []string   `json:"articles"`
	ContextNote string     `json:"contextNote,omitempty"`
	Truncated   bool       `json:"truncated,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func planningView(r domain.PlanningRun) *PlanningView {
	v := &PlanningView{ID: r.ID, State: string(r.State), StepID: r.StepID(), Attempt: r.Fence, Used: r.Used,
		MaxAttempts: domain.MaxPlanningAttempts, Agent: r.Agent, Model: r.Model, RunnerID: r.RunnerID,
		HasSession: r.Session != "", WaitReason: string(r.WaitReason), WaitDetail: r.WaitDetail, NotBefore: r.NotBefore,
		Feedback: r.Feedback, Reason: r.Reason, Revision: r.Revision, IssueText: r.Context.IssueText != "",
		Articles: []string{}, ContextNote: r.Context.Note, Truncated: r.Context.Truncated, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt}
	for _, a := range r.Context.Articles {
		v.Articles = append(v.Articles, a.ID)
	}
	return v
}

func revisionView(rev domain.PlanRevision) *RevisionView {
	p := rev.Plan()
	v := &RevisionView{Number: rev.Number(), Hash: rev.Hash(), Risk: string(rev.Risk()), Summary: p.Summary,
		MaxParallel: p.MaxParallel, Steps: make([]PlanStepView, 0, len(p.Steps)), Contracts: orEmpty(p.Contracts),
		Migrations: orEmpty(p.Migrations), Tests: orEmpty(p.Tests), Docs: orEmpty(p.Docs), Repositories: []PlanRepositoryView{},
		DroppedCapabilities: []DroppedCapabilityView{}, CreatedBy: rev.CreatedBy(),
		CreatedAt: rev.CreatedAt()}
	for _, d := range p.DroppedCapabilities {
		v.DroppedCapabilities = append(v.DroppedCapabilities, DroppedCapabilityView{Step: d.Step, Capability: d.Capability})
	}
	for _, s := range p.Steps {
		v.Steps = append(v.Steps, PlanStepView{Key: s.Key, Title: s.Title, Repository: s.Repository, Role: s.StepRole(),
			Scope: orEmpty(s.Scope), DependsOn: orEmpty(s.DependsOn), Capabilities: orEmpty(s.Capabilities), Reads: orEmpty(s.Reads)})
	}
	for _, name := range p.TouchedRepositories() {
		v.Repositories = append(v.Repositories, PlanRepositoryView{Repository: name, Why: p.RepositoryReason(name)})
	}
	return v
}

// DetailView is GET /api/tasks/{id}.
type DetailView struct {
	Task      TaskView       `json:"task"`
	Revision  *RevisionView  `json:"revision"`
	Planning  *PlanningView  `json:"planning"`
	Execution *ExecutionView `json:"execution"`
	CanManage bool           `json:"canManage"`
	// CanWork: the caller may start the agent on the task, answer the planner, cancel, retry and resume it (KIN-384);
	// whyNot says why a member may not: member_starts_off | not_your_task. StartedBy is the login of whoever started the
	// agent last, or created the task before any start.
	CanWork bool `json:"canWork"`
	// CanStop (KIN-551): the caller may pause and resume the task (the managers, and the member who created it, even
	// when members' starts are off).
	CanStop   bool   `json:"canStop"`
	WhyNot    string `json:"whyNot,omitempty"`
	StartedBy string `json:"startedBy,omitempty"`
	// CanMergeWithoutCI: the caller may merge a task's pull requests without CI checks (KIN-113: the Owner).
	CanMergeWithoutCI bool     `json:"canMergeWithoutCI"`
	Time              TimeView `json:"time"`
	// PullRequests is the task's change set (KIN-36): each published branch and its pull request.
	PullRequests []PullRequestView `json:"pullRequests"`
	// KIN-38: the YouTrack write-back (null without an issue) and the documentation decision (null when none).
	Publication *PublicationView `json:"publication"`
	Docs        *DocsView        `json:"docs"`
	// Artifacts are the files the task's attempts returned (KIN-131), newest first; each names its step and fence.
	Artifacts []ArtifactView `json:"artifacts"`
	// Description and Files are what the person gave with the task (KIN-368); a task with a card has its files there.
	// CanAddFiles: the reader manages the task and it was not planned yet.
	Description string           `json:"description,omitempty"`
	Files       []AttachmentView `json:"files"`
	CanAddFiles bool             `json:"canAddFiles,omitempty"`
}

// PublicationView is the task's YouTrack write-back: pending writes are awaiting publication (retried while
// YouTrack is unavailable), failed ones were given up (lastError says why).
type PublicationView struct {
	Pending   int `json:"pending"`
	Failed    int `json:"failed"`
	Published int `json:"published"`
	// Superseded counts outdated state/article writes skipped because a newer one replaced them (KIN-117).
	Superseded int    `json:"superseded,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

// DocsView is the documentation decision of the latest completed run: updated | not_applicable (with the reason)
// | unstated; rejected lists articles outside the approved scope.
type DocsView struct {
	Status   string            `json:"status"`
	Reason   string            `json:"reason,omitempty"`
	Articles []DocsArticleView `json:"articles"`
	Rejected []string          `json:"rejected"`
}

// DocsArticleView is one updated article section.
type DocsArticleView struct {
	Article string `json:"article"`
	Section string `json:"section"`
}

func publicationView(p *app.Publication) *PublicationView {
	if p == nil {
		return nil
	}
	return &PublicationView{Pending: p.Pending, Failed: p.Failed, Published: p.Published, Superseded: p.Superseded,
		LastError: p.LastError}
}

func docsView(d *domain.DocsDecision) *DocsView {
	if d == nil {
		return nil
	}
	v := &DocsView{Status: string(d.Status), Reason: d.Reason, Articles: []DocsArticleView{}, Rejected: []string{}}
	for _, a := range d.Articles {
		v.Articles = append(v.Articles, DocsArticleView{Article: a.Article, Section: a.Section})
	}
	v.Rejected = append(v.Rejected, d.Rejected...)
	return v
}

// PullRequestView is one published branch of the task and its pull request into the integration branch: state
// opening | open | failed; URL only as an https link.
type PullRequestView struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	HeadSHA    string `json:"headSha"`
	State      string `json:"state"`
	Number     int    `json:"number,omitempty"`
	URL        string `json:"url,omitempty"`
	Base       string `json:"base,omitempty"`
	Error      string `json:"error,omitempty"`
	// KIN-37: CI on the head (pending | passed | failed, "" before a result) with the failed checks, the step's CI
	// fix rounds of MaxCIFixRounds, and the merge into the base (waiting | merged | failed) with why.
	CI          string `json:"ci,omitempty"`
	CIDetail    string `json:"ciDetail,omitempty"`
	CIRound     int    `json:"ciRound"`
	CIMaxRounds int    `json:"ciMaxRounds"`
	// Current: it belongs to the task's current run. MergeWaitsForOthers: the first merge of a task over several
	// repositories waits until all its pull requests are ready; mergeError says for which (KIN-327).
	Current             bool `json:"current"`
	MergeWaitsForOthers bool `json:"mergeWaitsForOthers,omitempty"`
	// CINoChecksSince: the head has had no check run at all since then (a repository without CI, KIN-105); the task
	// is blocked after CINoChecksBlockMinutes without one.
	CINoChecksSince        *time.Time `json:"ciNoChecksSince,omitempty"`
	CINoChecksBlockMinutes int        `json:"ciNoChecksBlockMinutes"`
	// CINoChecksMergeMinutes: without any check, the head is merged like after a green CI after this long unless the
	// project requires CI (KIN-436).
	CINoChecksMergeMinutes int `json:"ciNoChecksMergeMinutes"`
	// CIWaived: this head is merged without CI (the Owner's, KIN-113, or the project's setting, KIN-436); it holds while
	// the head has no check run. CIWaivedReason "no_ci_checks": by the setting, as no CI checks are configured.
	CIWaived       bool   `json:"ciWaived,omitempty"`
	CIWaivedReason string `json:"ciWaivedReason,omitempty"`
	Merge          string `json:"merge,omitempty"`
	MergeSHA       string `json:"mergeSha,omitempty"`
	// MergedHead is the commit somebody merged on GitHub when it is not HeadSHA, the checked one (KIN-611).
	MergedHead string `json:"mergedHead,omitempty"`
	MergeError string `json:"mergeError,omitempty"`
	// MergeCause says why a refused merge was refused (KIN-528); for a conflict the agent stopped on, MergeConflicts are
	// the first of the MergeConflictsTotal conflicting files (the runner's paths: untrusted).
	MergeCause     string   `json:"mergeCause,omitempty"`
	MergeConflicts []string `json:"mergeConflicts,omitempty"`
	// AgentOnRetry: retrying this refused conflict hands it to the agent at once; the button may say so.
	AgentOnRetry        bool `json:"agentOnRetry,omitempty"`
	MergeConflictsTotal int  `json:"mergeConflictsTotal,omitempty"`
	// MergeConflictsAtLeast: the kept list was full, so the total is a lower bound.
	MergeConflictsAtLeast bool      `json:"mergeConflictsAtLeast,omitempty"`
	UpdatedAt             time.Time `json:"updatedAt"`
}

// inMergeOrder puts the pull requests of the current run in the order they are merged, after those of earlier runs.
func inMergeOrder(arts []domain.GitArtifact, e *domain.Execution) []domain.GitArtifact {
	if e == nil {
		return arts
	}
	var earlier, current []domain.GitArtifact
	for _, a := range arts {
		if a.ExecutionID == e.ID {
			current = append(current, a)
		} else {
			earlier = append(earlier, a)
		}
	}
	return append(earlier, domain.MergeOrder(*e, current)...)
}

// maxViewConflicts bounds the conflicting files a pull request names.
const maxViewConflicts = 8

func pullRequestViews(arts []domain.GitArtifact, e *domain.Execution, agent map[string]bool) []PullRequestView {
	out := make([]PullRequestView, 0, len(arts))
	for _, a := range inMergeOrder(arts, e) {
		v := PullRequestView{Repository: a.Repository, Branch: a.Branch, HeadSHA: a.HeadSHA, State: string(a.State),
			Number: a.PRNumber, Base: a.PRBase, Error: a.Error, CI: string(a.CI), CIDetail: a.CIDetail,
			CIMaxRounds: domain.MaxCIFixRounds, Merge: string(a.Merge), MergeSHA: a.MergeSHA, MergedHead: a.MergedHead, MergeError: a.MergeError,
			CINoChecksBlockMinutes: int(domain.NoCIBlockAfter / time.Minute), CIWaived: a.CIWaivedOnHead(),
			CINoChecksMergeMinutes: int(domain.NoCIMergeAfter / time.Minute),
			UpdatedAt:              a.UpdatedAt, Current: e != nil && e.ID == a.ExecutionID,
			MergeWaitsForOthers: a.Merge == domain.MergeWaiting && strings.HasPrefix(a.MergeError, domain.HoldOthers)}
		if v.CIWaived && a.CIWaivedByPolicy {
			v.CIWaivedReason = "no_ci_checks"
		}
		if a.CIHeadSHA != a.HeadSHA { // a result of an older head is no result of this one
			v.CI, v.CIDetail = "", ""
		} else if since := a.NoChecksSince; !since.IsZero() && a.CI == domain.CIPending {
			v.CINoChecksSince = &since
		}
		if a.Merge == domain.MergeFailed {
			v.MergeCause = string(a.MergeCause)
		}
		if e != nil && e.ID == a.ExecutionID {
			if s := e.Step(a.StepID); s != nil {
				v.CIRound = s.CIRound
				v.AgentOnRetry = a.Merge == domain.MergeFailed && agent[a.StepID]
				// A round that never started for want of rounds left only the previous one's files: not this refusal's.
				if v.MergeCause == string(domain.CauseConflict) && s.ConflictStop != "" && s.ConflictStop != domain.ConflictStopRounds {
					v.MergeConflicts, v.MergeConflictsTotal = plaintext.ShownPaths(s.Conflicts[:min(len(s.Conflicts), maxViewConflicts)]), len(s.Conflicts)
					v.MergeConflictsAtLeast = len(s.Conflicts) == domain.MaxConflictPaths
				}
			}
		}
		if strings.HasPrefix(a.PRURL, "https://") {
			v.URL = a.PRURL
		}
		out = append(out, v)
	}
	return out
}

// ListItemView is a task in the list with its time.
type ListItemView struct {
	TaskView
	Time TimeView `json:"time"`
	// Group is the task's group of the owner's states, told with group= and counts=1 (KIN-627).
	Group string `json:"group,omitempty"`
	// Relations is what the task's tracker card is linked with; absent when there is nothing to count (KIN-688).
	Relations *RelationsView `json:"relations,omitempty"`
}

// RelationsView has the shape of a board card's relations (the tracker's RelationsView).
type RelationsView struct {
	BlockedBy int           `json:"blockedBy,omitempty"`
	Blocks    int           `json:"blocks,omitempty"`
	Subtasks  *SubtasksView `json:"subtasks,omitempty"`
	Parent    bool          `json:"parent,omitempty"`
}

// SubtasksView is how many subtasks are done.
type SubtasksView struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

func relationsView(r domain.Relations) *RelationsView {
	if r == (domain.Relations{}) {
		return nil
	}
	v := &RelationsView{BlockedBy: r.BlockedBy, Blocks: r.Blocks, Parent: r.Parent}
	if r.Subtasks > 0 {
		v.Subtasks = &SubtasksView{Done: r.SubtasksDone, Total: r.Subtasks}
	}
	return v
}

// ListView is GET /api/tasks: a page of at most app.MaxTaskList tasks, newest first, and the agent time of every task
// the filter selects. Truncated: more tasks follow, the next page is asked with cursor=next. Counts (counts=1) are the
// owner's groups' sizes over every task of the projects in scope (KIN-627).
type ListView struct {
	Tasks     []ListItemView `json:"tasks"`
	Total     AgentTimeView  `json:"total"`
	Truncated bool           `json:"truncated"`
	Next      string         `json:"next,omitempty"`
	Counts    map[string]int `json:"counts,omitzero"`
}

// EventView is one recorded runner event of an attempt. Data is the process's output as text, never markup.
type EventView struct {
	Seq     int64     `json:"seq"`
	Kind    string    `json:"kind"`
	At      time.Time `json:"at"`
	Stream  string    `json:"stream,omitempty"`
	Offset  int64     `json:"offset,omitempty"`
	Data    string    `json:"data,omitempty"`
	Bytes   int64     `json:"bytes,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Omitted bool      `json:"omitted,omitempty"`
}

// EventPageView is a page of an attempt's events: ask again with after=next (right away while more).
type EventPageView struct {
	Events []EventView `json:"events"`
	Next   int64       `json:"next"`
	More   bool        `json:"more"`
}

// InstructionFileView is an instruction file of the attempt's worktree: path (untrusted text), SHA-256, size.
type InstructionFileView struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Symlink bool   `json:"symlink,omitempty"`
}

// ChangedFileView is a path the attempt changed: A, M, D or T (renames show as D + A).
type ChangedFileView struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// InstructionChangeView is an instruction file whose hash changed during the attempt (empty: absent).
type InstructionChangeView struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// PreparedView is the latest workspace.prepared of an attempt.
type PreparedView struct {
	At                    time.Time             `json:"at"`
	Repository            string                `json:"repository"`
	Branch                string                `json:"branch"`
	Base                  string                `json:"base"`
	BaseSHA               string                `json:"baseSha"`
	Instructions          []InstructionFileView `json:"instructions"`
	InstructionsTruncated bool                  `json:"instructionsTruncated,omitempty"`
	Reads                 []RepositoryReadView  `json:"reads"`
}

// RepositoryReadView is another repository the agent could read (KIN-329): the commit of its copy, or why there is none
// (missing: not_in_project | off | no_access | fetch_failed | too_large | no_space | timeout | failed).
type RepositoryReadView struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch,omitempty"`
	SHA        string `json:"sha,omitempty"`
	LeftOut    int    `json:"leftOut,omitempty"`
	Missing    string `json:"missing,omitempty"`
}

// ChangesView is the latest workspace.changes of an attempt.
type ChangesView struct {
	At                  time.Time               `json:"at"`
	Branch              string                  `json:"branch"`
	BaseSHA             string                  `json:"baseSha"`
	HeadSHA             string                  `json:"headSha"`
	Files               []ChangedFileView       `json:"files"`
	FilesTotal          int                     `json:"filesTotal"`
	Truncated           bool                    `json:"truncated,omitempty"`
	InstructionsChanged []InstructionChangeView `json:"instructionsChanged"`
}

// WorkspaceView is GET …/attempts/{fence}/workspace: the attempt's latest workspace reports, null where none.
type WorkspaceView struct {
	Prepared *PreparedView `json:"prepared"`
	Changes  *ChangesView  `json:"changes"`
}

// CreateRequest is POST /api/tasks.
type CreateRequest struct {
	ProjectID  string `json:"projectId"`
	Title      string `json:"title"`
	Repository string `json:"repository,omitempty"` // where planning starts; "": the project's main one (KIN-325)
	// Description is what the person wants (KIN-368, Markdown); on the built-in board it becomes the card's.
	Description string `json:"description,omitempty"`
	// RequestKey is the form submission's key (KIN-397): a retry with it answers with the task the first try created.
	RequestKey string `json:"requestKey,omitempty"`
}

// MockRunRequest is POST /api/tasks/{id}/mock-run.
type MockRunRequest struct {
	Scenario string `json:"scenario"`
}

// CancelRequest is POST /api/tasks/{id}/cancel.
type CancelRequest struct {
	Reason string `json:"reason"`
}

// Register adds the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks", h.list)
	mux.HandleFunc("POST /api/tasks", h.create)
	mux.HandleFunc("GET /api/tasks/{id}", h.get)
	mux.HandleFunc("GET /api/projects/{id}/repositories", h.repositories)
	mux.HandleFunc("POST /api/tasks/{id}/mock-run", h.mockRun)
	mux.HandleFunc("POST /api/tasks/{id}/plan", h.plan)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", h.cancel)
	mux.HandleFunc("POST /api/tasks/{id}/retry", h.retry)
	mux.HandleFunc("POST /api/tasks/{id}/pause", h.pause) // KIN-533
	mux.HandleFunc("POST /api/tasks/{id}/resume", h.resume)
	mux.HandleFunc("POST /api/tasks/{id}/raise", func(w http.ResponseWriter, r *http.Request) { h.taskAction(w, r, h.Service.RaiseTaskAs) })
	mux.HandleFunc("POST /api/tasks/{id}/pin", func(w http.ResponseWriter, r *http.Request) { h.taskAction(w, r, h.Service.PinTaskAs) })
	mux.HandleFunc("POST /api/tasks/{id}/unpin", func(w http.ResponseWriter, r *http.Request) { h.taskAction(w, r, h.Service.UnpinTaskAs) })
	mux.HandleFunc("POST /api/tasks/{id}/retry-merge", h.retryMerge)
	mux.HandleFunc("POST /api/tasks/{id}/merge-without-ci", h.mergeWithoutCI)
	mux.HandleFunc("GET /api/tasks/{id}/steps/{step}/attempts/{fence}/events", h.events)
	mux.HandleFunc("GET /api/tasks/{id}/steps/{step}/attempts/{fence}/workspace", h.workspace)
	mux.HandleFunc("GET /api/tasks/{id}/steps/{step}/attempts/{fence}/thinking", h.thinking)
	mux.HandleFunc("GET /api/tasks/{id}/steps/{step}/attempts/{fence}/tools", h.attemptTools)
	h.registerDiscussion(mux)
	h.registerAgentNotes(mux)     // KIN-398
	h.registerInterrupt(mux)      // KIN-532
	h.registerTaskChat(mux)       // KIN-417
	h.registerTalk(mux)           // KIN-435
	h.registerDecisions(mux)      // KIN-480
	h.registerTrackerActions(mux) // KIN-487
	h.registerAttachments(mux)
	h.registerArtifacts(mux)
	h.registerShares(mux) // KIN-133
}

func (h *Handler) now() time.Time { return h.Service.Now().UTC() }

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	var limit *domain.LimitError
	switch {
	case errors.Is(err, app.ErrMemberStartsOff):
		httpx.WriteError(w, http.StatusForbidden, string(app.RefusedStartsOff), "the Owner has not let this project's members start agents")
	case errors.Is(err, app.ErrNotYourTask):
		httpx.WriteError(w, http.StatusForbidden, string(app.RefusedNotYours), "members work on the tasks they created")
	case errors.As(err, &limit):
		w.Header().Set("Retry-After", strconv.Itoa(int(limit.RetryAfter.Seconds())))
		httpx.WriteError(w, http.StatusTooManyRequests, limit.Code, limit.Error())
	case errors.Is(err, app.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner or a project admin may do this")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "task or project not found")
	case errors.Is(err, domain.ErrInvalidTransition), errors.Is(err, domain.ErrConflict),
		errors.Is(err, domain.ErrStaleRevision):
		httpx.WriteError(w, http.StatusConflict, "invalid_state", "the task's state does not allow this")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	case errors.Is(err, app.ErrRequestKeyUsed): // KIN-435
		httpx.WriteError(w, http.StatusConflict, "request_key_used", "these words were stored already, as a message of another kind")
	case errors.Is(err, app.ErrBoardFull):
		httpx.WriteError(w, http.StatusConflict, "too_many_issues", "the project has too many cards")
	case errors.Is(err, app.ErrPlannerUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "planner_unavailable", "the AI planner is not configured")
	default:
		h.logger().Error("tasks API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func taskView(t domain.Task) TaskView {
	return TaskView{ID: t.ID, ProjectID: t.ProjectID, Title: t.Title, YouTrackIssue: t.YouTrackIssue,
		Issue: issueRef(t.Issue()), State: string(t.State),
		BlockReason: string(t.BlockReason), Reason: t.Reason.Detail, PlanRevision: t.PlanRevision, Paused: t.Paused, Pinned: t.Pinned, Repository: t.Repository, CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt}
}

// attemptError is the error an attempt shows: the interrupt's marks are states of their own, not errors (KIN-532).
func attemptError(a domain.Attempt) string {
	if a.InterruptPending() || a.Interrupted() {
		return ""
	}
	return a.Error
}

func orEmpty(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func executionView(e domain.Execution, now time.Time, manager bool) *ExecutionView {
	v := &ExecutionView{ID: e.ID, PlanRevision: e.PlanRevision, PlanHash: e.PlanHash, State: string(e.State),
		Reason: e.Reason, CreatedAt: e.CreatedAt, FinishedAt: e.FinishedAt, Steps: make([]StepView, 0, len(e.Steps)),
		AgentTime: agentTimeView(e.AgentTime(now))}
	var total domain.AgentUsage
	for _, s := range e.Steps {
		sv := StepView{ID: s.ID, Key: s.Key, Title: s.Title, Repository: s.Repository, DependsOn: orEmpty(s.DependsOn),
			State: string(s.State), WaitReason: string(s.WaitReason), Reason: s.Reason, RunnerID: s.RunnerID, Fence: s.Fence,
			Attempts: make([]AttemptView, 0, len(s.Attempts)), AgentTime: agentTimeView(s.AgentTime(now)), Review: reviewLoopView(s),
			Report: s.HumanReport()}
		for _, a := range s.Attempts {
			st, d := a.Work(now)
			rules, hidden := ruleFilesView(a.Report.Rules, manager)
			sv.Attempts = append(sv.Attempts, AttemptView{Number: a.Number, RunnerID: a.RunnerID, Fence: a.Fence,
				State: string(a.State), Error: attemptError(a), InterruptPending: a.InterruptPending(), Interrupted: a.Interrupted(),
				StartedAt: a.StartedAt, FinishedAt: a.FinishedAt, Agent: a.Agent,
				WorkStartedAt: a.WorkStart, WorkEndedAt: a.WorkEnd, WorkStatus: string(st), WorkMs: d.Milliseconds(),
				Session: a.Report.Session, Model: a.Report.Model, CLIVersion: a.Report.Version, Usage: usageView(a.Report.Usage),
				Role: a.Role, Round: a.Round, TestStatus: a.TestStatus(), Rules: rules,
				RulesMore: a.Report.RulesMore, MachineRulesHidden: hidden})
			total.Add(a.Report.Usage)
		}
		v.Steps = append(v.Steps, sv)
	}
	v.Usage, v.Summary = usageView(total), e.HumanSummary()
	return v
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v := r.URL.Query()
	q := app.TaskQuery{ProjectID: v.Get("projectId"), Group: domain.OwnerState(v.Get("group")), Cursor: v.Get("cursor"),
		Counts: v.Get("counts") == "1" || v.Get("counts") == "true"}
	for _, v := range r.URL.Query()["state"] {
		for st := range strings.SplitSeq(v, ",") {
			if st != "" {
				q.States = append(q.States, domain.TaskState(st))
			}
		}
	}
	l, err := h.Service.ListTasks(r.Context(), p, q)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := ListView{Tasks: make([]ListItemView, 0, len(l.Tasks)), Total: agentTimeView(l.Total), Truncated: l.Truncated, Next: l.Next}
	if l.Counts != nil {
		out.Counts = map[string]int{}
		for g, n := range l.Counts {
			out.Counts[string(g)] = n
		}
	}
	for _, it := range l.Tasks {
		out.Tasks = append(out.Tasks, ListItemView{TaskView: taskView(it.Task), Time: timeView(it.Time), Group: string(it.Group),
			Relations: relationsView(it.Relations)})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request, p auth.Principal, id string, status int) {
	d, err := h.Service.TaskDetail(r.Context(), p, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	v := DetailView{Task: taskView(d.Task), CanManage: d.CanManage, CanWork: d.CanWork, CanStop: d.CanStop, WhyNot: string(d.WhyNot),
		StartedBy: d.StartedBy, CanMergeWithoutCI: d.CanMergeWithoutCI, Time: timeView(d.Time),
		PullRequests: pullRequestViews(d.ChangeSet, d.Execution, d.AgentOnRetry), Publication: publicationView(d.Publication),
		Docs: docsView(d.Docs), Artifacts: artifactViews(d.Artifacts), Description: d.Description,
		Files: attachmentViews(d.Files, h.now()), CanAddFiles: d.CanAddFiles}
	if d.Revision != nil {
		v.Revision = revisionView(*d.Revision)
	}
	if d.Planning != nil {
		v.Planning = planningView(*d.Planning)
	}
	if d.Execution != nil {
		v.Execution = executionView(*d.Execution, h.now(), d.CanManage)
	}
	httpx.WriteJSON(w, status, v)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusOK)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req CreateRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	t, err := h.Service.CreateTaskAs(r.Context(), p, app.ManualTask{ProjectID: req.ProjectID, Title: req.Title,
		Description: req.Description, Repository: req.Repository, RequestKey: req.RequestKey})
	if err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, t.ID, http.StatusCreated)
}

// RepositoryChoice is a repository of a project as its members see it: to choose one for a task (KIN-325).
type RepositoryChoice struct {
	Name        string `json:"name"` // owner/name
	Role        string `json:"role,omitempty"`
	Description string `json:"description,omitempty"`
	Main        bool   `json:"main,omitempty"`
}

// RepositoryChoices is GET /api/projects/{id}/repositories.
type RepositoryChoices struct {
	Repositories []RepositoryChoice `json:"repositories"`
}

func (h *Handler) repositories(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rs, err := h.Service.ProjectRepositories(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := RepositoryChoices{Repositories: make([]RepositoryChoice, 0, len(rs))}
	for _, x := range rs {
		out.Repositories = append(out.Repositories, RepositoryChoice{Name: x.Name, Role: x.Role, Description: x.Description, Main: x.Main})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) mockRun(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req MockRunRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if _, err := h.Service.RunMock(r.Context(), p, r.PathValue("id"), req.Scenario); err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusAccepted)
}

// plan starts the AI planner (KIN-34): 202 with the task ANALYZING and its planning run.
func (h *Handler) plan(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if _, err := h.Service.StartPlanning(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusAccepted)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req CancelRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if _, err := h.Service.CancelTaskAs(r.Context(), p, r.PathValue("id"), req.Reason); err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusOK)
}

func (h *Handler) retry(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if _, err := h.Service.RetryTask(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusOK)
}

// pause pauses a READY or RUNNING task (KIN-533); pausing a paused task answers the same.
func (h *Handler) pause(w http.ResponseWriter, r *http.Request) {
	h.taskAction(w, r, h.Service.PauseTaskAs)
}

// resume lifts a task's pause (KIN-533), or resumes a task BLOCKED on CI (KIN-105).
func (h *Handler) resume(w http.ResponseWriter, r *http.Request) {
	h.taskAction(w, r, h.Service.ResumeTaskAs)
}

// retryMerge retries the refused merge of a task BLOCKED on CI (KIN-105).
func (h *Handler) retryMerge(w http.ResponseWriter, r *http.Request) {
	h.taskAction(w, r, h.Service.RetryMergeAs)
}

// MergeWithoutCIRequest is POST /api/tasks/{id}/merge-without-ci: Confirm must be true (KIN-113).
type MergeWithoutCIRequest struct {
	Confirm bool `json:"confirm"`
}

// mergeWithoutCI is the Owner's explicit merge of a task BLOCKED on CI whose pull requests have no CI checks
// (KIN-113); it needs {"confirm": true}.
func (h *Handler) mergeWithoutCI(w http.ResponseWriter, r *http.Request) {
	if _, ok := principal(w, r); !ok {
		return
	}
	var req MergeWithoutCIRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation",
			Message: "confirm the merge without CI", Field: "confirm"})
		return
	}
	p, _ := principal(w, r)
	id := r.PathValue("id")
	if err := h.Service.CheckMergeWithoutCIAs(r.Context(), p, id); err != nil { // before the step-up
		h.fail(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return MergeWithoutCIScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.taskAction(w, r, h.Service.MergeWithoutCIAs)
	})).ServeHTTP(w, r)
}

func (h *Handler) taskAction(w http.ResponseWriter, r *http.Request,
	act func(context.Context, auth.Principal, string) (domain.Task, error)) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if _, err := act(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	h.detail(w, r, p, r.PathValue("id"), http.StatusOK)
}

func nonNegative(w http.ResponseWriter, field, s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "number", Field: field})
		return 0, false
	}
	return n, true
}

func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fence, ok := nonNegative(w, "fence", r.PathValue("fence"))
	if !ok {
		return
	}
	after, ok := nonNegative(w, "after", r.URL.Query().Get("after"))
	if !ok {
		return
	}
	pg, err := h.Service.AttemptEvents(r.Context(), p, r.PathValue("id"), r.PathValue("step"), fence, after)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := EventPageView{Events: make([]EventView, 0, len(pg.Events)), Next: pg.Next, More: pg.More}
	for _, e := range pg.Events {
		out.Events = append(out.Events, EventView{Seq: e.Seq, Kind: e.Kind, At: e.At, Stream: e.Stream, Offset: e.Offset,
			Data: e.Data, Bytes: e.Bytes, Reason: e.Reason, Omitted: e.Omitted})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ThinkingView is GET …/attempts/{fence}/thinking (KIN-371): the last part of what the attempt's agent thinks, live
// only, plain untrusted text. State: text | waiting | hidden | none | ended | off. Text starts at from: later than
// after= when the older part is gone; ask on with after=next. With peek=1 the text is left out.
type ThinkingView struct {
	State  string `json:"state"`
	Text   string `json:"text,omitempty"`
	From   int64  `json:"from"`
	Next   int64  `json:"next"`
	Active bool   `json:"active"`
}

func (h *Handler) thinking(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fence, ok := nonNegative(w, "fence", r.PathValue("fence"))
	if !ok {
		return
	}
	after, ok := nonNegative(w, "after", r.URL.Query().Get("after"))
	if !ok {
		return
	}
	t, err := h.Service.AttemptThinking(r.Context(), p, r.PathValue("id"), r.PathValue("step"), fence, after)
	if err != nil {
		h.fail(w, err)
		return
	}
	if r.URL.Query().Get("peek") == "1" {
		t.Text = ""
	}
	httpx.WriteJSON(w, http.StatusOK, ThinkingView(t)) // Cache-Control: no-store
}

func (h *Handler) workspace(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fence, ok := nonNegative(w, "fence", r.PathValue("fence"))
	if !ok {
		return
	}
	ws, err := h.Service.AttemptWorkspace(r.Context(), p, r.PathValue("id"), r.PathValue("step"), fence)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, workspaceView(ws))
}

func workspaceView(ws app.AttemptWorkspace) WorkspaceView {
	var out WorkspaceView
	if p := ws.Prepared; p != nil {
		v := &PreparedView{At: p.At, Repository: p.Repository, Branch: p.Branch, Base: p.Base, BaseSHA: p.BaseSHA,
			Instructions: make([]InstructionFileView, 0, len(p.Instructions)), InstructionsTruncated: p.InstructionsTruncated,
			Reads: make([]RepositoryReadView, 0, len(p.Reads))}
		for _, f := range p.Instructions {
			v.Instructions = append(v.Instructions, InstructionFileView(f))
		}
		for _, r := range p.Reads {
			v.Reads = append(v.Reads, RepositoryReadView(r))
		}
		out.Prepared = v
	}
	if c := ws.Changes; c != nil {
		v := &ChangesView{At: c.At, Branch: c.Branch, BaseSHA: c.BaseSHA, HeadSHA: c.HeadSHA,
			Files: make([]ChangedFileView, 0, len(c.Files)), FilesTotal: c.FilesTotal, Truncated: c.Truncated,
			InstructionsChanged: make([]InstructionChangeView, 0, len(c.InstructionsChanged))}
		for _, f := range c.Files {
			cf := ChangedFileView(f)
			cf.Path = plaintext.ShownPath(cf.Path)
			v.Files = append(v.Files, cf)
		}
		for _, f := range c.InstructionsChanged {
			ic := InstructionChangeView(f)
			ic.Path = plaintext.ShownPath(ic.Path)
			v.InstructionsChanged = append(v.InstructionsChanged, ic)
		}
		out.Changes = v
	}
	return out
}
