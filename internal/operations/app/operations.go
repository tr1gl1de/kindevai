// Package app is the catalogue of operations on the panel that something acting for a person may call: an MCP client
// with the person's token (KIN-644), and the panel's own orchestrator (KIN-654). The tracker's operations and the start
// of an agent join as Extensions (KIN-651). It is deliberately a short list, independent of any transport. Every operation goes through the same application services as the web UI, with
// the rights the person has at this moment, narrowed by the Subject. Everything that arrives in an argument is
// untrusted input, stored as the person's message or task text; it never changes rights or autonomy.
//
// Not reachable by any operation, by design: merging into dev or main and confirming a merge, approving plans, rights
// and members, secrets, runners, integrations, settings and tokens.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Subject says on whose behalf and in what scope an operation runs.
type Subject struct {
	Principal   auth.Principal // the person, as they are now
	CanAct      bool           // false: read only
	AllProjects bool
	ProjectIDs  []string // the projects when not AllProjects
	Origin      Origin
	// Gate (optional) is the caller's own rule for writes: it is asked after the arguments and the scope are checked,
	// before anything changes. A *Refusal keeps the operation from running and is what the caller is told. nil: none,
	// as for a person's own MCP client; its read or act mode is CanAct. A *Handled says the gate carried the write out.
	Gate func(ctx context.Context, p Pending) error
	// Only (optional) narrows the operations to the ones it names; the others are unknown to this subject.
	// Outside (optional) words the refusal for a project the subject does not reach; nil, or a nil answer: ErrNotFound.
	Outside func(projectID string) error
	Only    func(name string) bool
	// OnlyTask (optional): the one task the operations that name a task may name (KIN-655); any other is not found.
	OnlyTask string
	// Admit (optional) is asked before anything else of a call of a known operation: a *Refusal stops it.
	Admit func(ctx context.Context) error
	// Run (optional) is the caller's own handle of the run behind the subject, for a Private operation.
	Run any
	// Shape (optional) is what a read answers to this subject, for a caller that may pass on less than the person sees.
	Shape func(o Operation, result any) (any, error)
}

// Pending is a write about to run.
type Pending struct {
	Operation Operation
	ProjectID string // admitted
	TaskID    string // admitted; "" when the operation names no panel task
	Args      json.RawMessage
}

// The groups of tasks Panel.Grouped answers.
const (
	GroupPreparing = "preparing"
	GroupWorking   = "working"
	GroupWaiting   = "waiting"
)

// Extension is an operation another context provides. Its schema requires a projectId, which is admitted before Do; Do
// checks the person's own rights and words its refusals.
type Extension struct {
	Operation
	// ProjectOf names the project of the arguments when the schema has no projectId (KIN-706); it is admitted all the
	// same. ErrNotFound: no such thing.
	ProjectOf func(ctx context.Context, args json.RawMessage) (string, error)
	Do        func(ctx context.Context, c Subject, args json.RawMessage, call *Call) (any, error)
}

// Origin is where the call comes from, for the audit log and the mark on what it writes.
type Origin struct {
	Via  string // e.g. "MCP"
	Ref  string // the credential's id
	Name string // the person's name for it
}

// Mark is put before the words written through the origin, so people and agents see where they came from.
func (o Origin) Mark() string { return "[via " + o.Via + ": " + o.Name + "]" }

// Allows reports whether the scope covers the project. The person's own rights are checked besides.
func (s Subject) Allows(projectID string) bool {
	return s.AllProjects || slices.Contains(s.ProjectIDs, projectID)
}

// Project is a project the caller sees.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

// Task is a task in a list.
type Task struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Paused    bool      `json:"paused,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Step is a step of the task's latest run.
type Step struct {
	Key        string `json:"key"`
	Title      string `json:"title"`
	State      string `json:"state"`
	WaitReason string `json:"waitReason,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// Option of a question.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Question is an agent's open request for a decision.
type Question struct {
	ID          string   `json:"id"`
	Question    string   `json:"question"`
	Options     []Option `json:"options"`
	Recommended string   `json:"recommended,omitempty"`
	// Answerable: answer_question may answer it. Others are answered in the panel, which asks to confirm.
	Answerable bool `json:"answerable"`
}

// PullRequest of a task.
type PullRequest struct {
	Repository string `json:"repository"`
	URL        string `json:"url"`
	Number     int    `json:"number"`
	State      string `json:"state"`
	CI         string `json:"ci,omitempty"`
}

// TaskDetail is one task in full.
type TaskDetail struct {
	Task
	Description  string        `json:"description,omitempty"`
	PlanRisk     string        `json:"planRisk,omitempty"`
	RunState     string        `json:"runState,omitempty"`
	Steps        []Step        `json:"steps"`
	WaitingFor   []string      `json:"waitingFor"`
	Questions    []Question    `json:"questions"`
	PullRequests []PullRequest `json:"pullRequests"`
}

// Message of a task's chat.
type Message struct {
	Kind      string    `json:"kind"` // question | answer | plan | note
	From      string    `json:"from"` // user | agent | system
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewTask is a task to create.
type NewTask struct{ ProjectID, Title, Description, Repository, RequestKey string }

// Panel is what the tools need of the panel. Its errors are *Refusal for everything the caller may be told.
type Panel interface {
	Projects(ctx context.Context, p auth.Principal) ([]Project, error)
	// Tasks returns at most limit tasks of the project, newest first, and the cursor of the next page ("": none).
	Tasks(ctx context.Context, p auth.Principal, projectID string, states []string, cursor string, limit int) ([]Task, string, error)
	// ProjectOf names the project of a task, without any check of who asks.
	ProjectOf(ctx context.Context, taskID string) (string, error)
	Task(ctx context.Context, p auth.Principal, taskID string) (TaskDetail, error)
	// Messages returns the newest limit messages, oldest first, and whether there are older ones.
	Messages(ctx context.Context, p auth.Principal, taskID string, limit int) ([]Message, bool, error)
	CreateTask(ctx context.Context, p auth.Principal, t NewTask) (Task, error)
	// Send stores a message; kind "" lets the panel choose what the task takes now. It never interrupts. It returns
	// the kind stored.
	Send(ctx context.Context, p auth.Principal, taskID, kind, text, requestKey string) (string, error)
	Answer(ctx context.Context, p auth.Principal, taskID, questionID, option string) error
	Stop(ctx context.Context, p auth.Principal, taskID string) error
	Continue(ctx context.Context, p auth.Principal, taskID string) error
	// Grouped returns at most limit tasks of the project's group, and whether there are more.
	Grouped(ctx context.Context, p auth.Principal, projectID, group string, limit int) ([]Task, bool, error)
	// Raise, Pin and Unpin order the queue.
	Raise(ctx context.Context, p auth.Principal, taskID string) error
	Pin(ctx context.Context, p auth.Principal, taskID string) error
	Unpin(ctx context.Context, p auth.Principal, taskID string) error
}

// Refusal is a failure the client is told about, as a tool result with isError.
type Refusal struct{ Message string }

func (r *Refusal) Error() string { return r.Message }

// Handled is a Gate's answer when it carried the write out itself: Result is answered, the handler does not run.
type Handled struct{ Result any }

func (*Handled) Error() string { return "handled by the caller's gate" }

// Refuse makes a *Refusal.
func Refuse(msg string) error { return &Refusal{Message: msg} }

// ErrNotFound: no such thing, or not one this token may see.
var ErrNotFound = Refuse("not found")

// ErrUnknownOperation: no such operation for this subject.
var ErrUnknownOperation = errors.New("operations: unknown operation")

// KindMCPToolCalled is the audit kind of a call.
const KindMCPToolCalled = "mcp.tool_called"

// Call is one call as it is recorded: who, from where, which operation and how it ended, never the arguments.
type Call struct {
	Subject   Subject
	Operation string
	ProjectID string
	TaskID    string
	Outcome   string // started (an action, before it runs) | ok | refused | error
}

// Recorder writes calls to the audit log.
type Recorder interface {
	RecordCall(ctx context.Context, c Call) error
}

// Service runs operations.
type Service struct {
	Panel Panel
	Audit Recorder
	// Extensions are offered after the built-in operations.
	Extensions []Extension
	// Paused reports maintenance mode: actions are refused, reads are served.
	Paused func() bool
	Now    func() time.Time // nil: time.Now
	Logger *slog.Logger     // nil: discarded

	mu    sync.Mutex
	noted map[noteKey]time.Time // the reads recorded within the last readEvery
}

// Reads are polled, so one like the other is recorded once a minute: the audit log shares the only database writer.
const (
	readEvery = time.Minute
	maxNoted  = 4096
)

type noteKey struct {
	origin                                Origin
	operation, projectID, taskID, outcome string
}

// note records a call that changed nothing. Its failure does not fail the call.
func (s *Service) note(ctx context.Context, c Call) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	key := noteKey{c.Subject.Origin, c.Operation, c.ProjectID, c.TaskID, c.Outcome}
	at := now()
	s.mu.Lock()
	last, seen := s.noted[key]
	fresh := seen && at.Sub(last) < readEvery
	if !fresh {
		if s.noted == nil || len(s.noted) >= maxNoted {
			s.noted = map[noteKey]time.Time{}
		}
		s.noted[key] = at
	}
	s.mu.Unlock()
	if !fresh {
		s.record(ctx, c)
	}
}

// record writes what already happened: a failure is logged, never returned, so a client does not repeat an action
// that was done.
func (s *Service) record(ctx context.Context, c Call) {
	if err := s.Audit.RecordCall(ctx, c); err != nil && s.Logger != nil {
		s.Logger.Error("operations: recording a call", "operation", c.Operation, "err", err)
	}
}

// Right is the panel right the person needs besides the scope. The use case the handler calls enforces it at every
// call; the field says which one it is.
type Right string

const (
	RightView  Right = "view"  // see the project
	RightStart Right = "start" // start agents in the project (create tasks)
	RightAsk   Right = "ask"   // write in the task's chat
	RightWork  Right = "work"  // steer the task's agent
	RightStop  Right = "stop"  // pause and continue the task
	RightQueue Right = "queue" // order the queue (Owner or project manager)
	RightEdit  Right = "edit"  // change the cards of the project's tracker
	// RightManageAI: use the project's chat with the orchestrator (Owner or project admin).
	RightManageAI Right = "manage_ai"
)

// Operation describes one operation: what a transport needs to offer it.
type Operation struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	Action      bool // changes something; false: reads
	Right       Right
	GateAs      string // of a write: the orchestrator's action whose gate rule covers it
	// Private: one run's own tool (KIN-701). Only a Subject whose Only names it is offered it; it has no gate rule, and
	// maintenance mode does not refuse it.
	Private bool
}
