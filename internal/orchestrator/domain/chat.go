package domain

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// Errors of the context.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	// ErrDuplicate: a system post with that idempotency key exists already.
	ErrDuplicate = errors.New("duplicate")
	// ErrChanged: what the person was shown is not what would be applied now (KIN-582).
	ErrChanged = errors.New("the proposal changed")
	// ErrInvalidMessage: an empty or overlong chat message.
	ErrInvalidMessage = errors.New("invalid message")
)

// Role is who wrote a chat message.
type Role string

// Roles of chat messages.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
)

// Origin is where a user's message came from.
type Origin string

// Origins: a person at the panel, or an external agent over MCP with that person's token (KIN-702). What an external
// agent writes never makes an action run without a person's tap.
const (
	OriginPanel Origin = ""
	OriginMCP   Origin = "mcp"
)

// Session is a project's orchestrator chat: one per project, shared by everybody who may use it (not per browser).
type Session struct {
	ID        string
	ProjectID string
	// OwnerID (KIN-652) is set instead of ProjectID for a person's main chat: their own, shown to nobody else.
	OwnerID   string
	CreatedAt time.Time
}

// Message is one chat line. Seq orders the project's messages (assigned by the store).
type Message struct {
	Seq       int64
	ID        string
	SessionID string
	ProjectID string
	OwnerID   string // the main chat's owner; ProjectID is then ""
	// Projects (assistant replies of the main chat) are the ones whose data the answer was written from: it is shown only
	// while the owner may manage all of them.
	Projects []string
	Role     Role
	AuthorID string // the user for RoleUser
	Text     string
	Key      string // idempotency key of a system post; empty for typed messages
	// RequestKey is the client's key of a typed message (KIN-580, platform/requestkey); "": none.
	RequestKey string
	Origin     Origin
	// Command is the name of the command the message is (command.go), "" for an ordinary one. The platform answers a
	// command itself: no run takes it up, and the CLI is not told of it.
	Command string
	// AnswersUpTo (assistant only): the reply answers the user messages up to this Seq.
	AnswersUpTo int64
	// Notice (platform messages) is what Text says, as a code with parameters; Text stays for clients that do not know it.
	Notice Notice
	// Report is how the report of Notice stands, looked up when the message is read (KIN-704); not stored.
	Report    *ReportStatus
	CreatedAt time.Time
	// Attachments are the files the message was sent with (attachment.go), read with the chat; not stored in the row.
	Attachments []Attachment
}

// Asker tells apart whose words a message is: a person's own and the ones an external agent wrote with their token are
// answered by separate runs, so neither borrows the other's say (KIN-702).
func (m Message) Asker() string {
	if m.Origin == OriginPanel {
		return m.AuthorID
	}
	return m.AuthorID + "\n" + string(m.Origin)
}

// NewUserMessage validates a message typed by a user.
func NewUserMessage(id string, s Session, authorID, text string, at time.Time) (Message, error) {
	text = strings.TrimSpace(plaintext.Clean(text)) // KIN-620: what was pasted and cannot be seen is not sent
	if text == "" || len(text) > MaxTextLen {
		return Message{}, ErrInvalidMessage
	}
	return Message{ID: id, SessionID: s.ID, ProjectID: s.ProjectID, OwnerID: s.OwnerID, Role: RoleUser, AuthorID: authorID, Text: text, CreatedAt: at}, nil
}

// Status of a decided action.
type Status string

// Statuses: Rejected never runs; Accepted passed every check; Applied and Failed are the outcome of running it.
const (
	StatusRejected Status = "rejected"
	StatusAccepted Status = "accepted"
	StatusApplied  Status = "applied"
	StatusFailed   Status = "failed"
	// StatusPending: a destructive or unnamed action waits for a person's tap (Confirm) or dismissal (Dismiss); nothing ran.
	StatusPending   Status = "pending_confirmation"
	StatusDismissed Status = "dismissed"
)

// Reason codes of a rejection (stable, shown to the owner).
const (
	ReasonMalformed     = "malformed"
	ReasonForbidden     = "forbidden"
	ReasonForeignTask   = "task_not_in_project"
	ReasonExecuteFailed = "execute_failed"
	// ReasonNotInterruptible: the task does not work (paused, finished...), so nothing would read the interrupt.
	ReasonNotInterruptible = "not_interruptible"
	// ReasonWrongState: the task is in no state for what was asked (KIN-582); the result names the state.
	ReasonWrongState   = "wrong_state"
	ReasonOtherProject = "other_project"
	ReasonRateLimited  = "rate_limited"
	// ReasonNotCovered (KIN-653): the run was not told of the project, as no machine could be.
	ReasonNotCovered   = "not_covered"
	ReasonNeedsConfirm = "needs_confirmation"
	// Why a report was not started (KIN-704): the project has nothing to read, or as many under way as it may.
	ReasonNoRepository = "no_repository"
	ReasonReportLimit  = "report_limit"
	// ReasonInterrupted: the action was interrupted before its outcome was stored and is not run again by itself: whether it
	// took effect is not known (KIN-592).
	ReasonInterrupted = "interrupted"
)

// ActionRecord is the stored decision on one action. Payload is kept (bounded) so the owner sees what was asked;
// PayloadHash is what the audit entry carries.
type ActionRecord struct {
	Seq int64
	ID  string
	// ProjectID is the project the action acts in; "" for a refused action of a main chat that fits none.
	ProjectID string
	// OwnerID is set for an action of a person's main chat.
	OwnerID     string
	SessionID   string
	MessageID   string // the chat message whose answer asked for it; may be empty
	Type        string // the allowlisted type, or "unknown" for a rejected one outside it
	Status      Status
	Reason      string
	PayloadHash string
	Payload     string
	// ModelHash and ModelPayload (bounded) are the model's own action when the policy rewrote it before it ran (KIN-562):
	// PayloadHash and Payload then describe what executed. Audit only, not stored in the row.
	ModelHash, ModelPayload string
	ActorID                 string
	// ConfirmedBy is who confirmed a held action; "" when nobody had to, or when it was not recorded (before KIN-592).
	ConfirmedBy string
	ConfirmedAt time.Time // when, with ConfirmedBy
	CreatedAt   time.Time
	// Result is what running the action reported: the ids a reorder skipped...
	Result string
	// TaskID is the task the action created, as the workflow reported it (KIN-572).
	TaskID string
	// Tasks are the project's tasks the action is about, looked up when it is read; not stored.
	Tasks []TaskRef
	// Proposal is what the payload asks to apply (KIN-582), made when the record is read; nil when it could not run.
	Proposal *Proposal
	// Issue is the tracker task a tracker action is about, as the server shows it to this reader (KIN-650); not stored.
	Issue *IssueRef
}

// Chat is the key of the conversation the action was asked in.
func (a ActionRecord) Chat() string {
	if a.OwnerID != "" {
		return MainChat(a.OwnerID)
	}
	return a.ProjectID
}

// Authority is the person on whose rights an accepted action runs: who confirmed it, or its author when nobody had to. false:
// it was confirmed and by whom is not recorded; the author's rights are never taken instead.
func (a ActionRecord) Authority() (userID string, known bool) {
	switch {
	case a.ConfirmedBy != "":
		return a.ConfirmedBy, true
	case a.Reason == ReasonNeedsConfirm: // a held action keeps this reason until it has an outcome
		return "", false
	}
	return a.ActorID, a.ActorID != ""
}

// FirstRunAfter is the earliest time the action can have run at: its confirmation or its creation, whichever is earlier (the
// clock may have been set back in between). false: that is not known, or lies in the future.
func (a ActionRecord) FirstRunAfter(now time.Time) (time.Time, bool) {
	at := a.CreatedAt
	if a.ConfirmedBy != "" && a.ConfirmedAt.Before(at) {
		at = a.ConfirmedAt
	}
	return at, !at.IsZero() && !a.CreatedAt.After(now) && !a.ConfirmedAt.After(now)
}

// TaskIDs are the ids to look up for the action: the task it created, then the ones its payload names. The latter are the
// model's text until the server finds them in the project.
func (a ActionRecord) TaskIDs() []string {
	var named []string
	if act, err := ParseAction([]byte(a.Payload)); err == nil {
		named = act.Tasks()
	}
	var ids []string
	for _, id := range append([]string{a.TaskID}, named...) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// CreatedUnder is the request key to find the created task by when the record does not name it: the process stopped between
// creating the task and storing the outcome, or the row is older than task_id. "" for an action that names its task, creates
// none or never ran.
func (a ActionRecord) CreatedUnder() string {
	if a.Type != string(ActionCreateTask) || a.TaskID != "" {
		return ""
	}
	switch a.Status {
	case StatusAccepted, StatusApplied, StatusFailed:
		return a.ID // what the executor creates the task with
	}
	return ""
}

// TaskRef is a task of the project as the server knows it. The title is untrusted text. RequestKey is the key it was
// created with (for the orchestrator's tasks the action's id), "" for none; it is not served.
type TaskRef struct{ ID, Title, State, RequestKey string }

// Outcome is what running an action reported: the platform's own text and the task it created.
type Outcome struct{ Text, TaskID string }

// ErrQueued: the tracker has not answered yet: the action stays accepted and is looked at again.
var ErrQueued = errors.New("queued for the tracker")

// ErrConflict: the action is not waiting for a decision (decided already, or never held).
var ErrConflict = errors.New("conflict")

// ExecError is an executor's failure with the stable reason the owner sees.
type ExecError struct {
	Reason string
	Err    error
}

func (e *ExecError) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *ExecError) Unwrap() error { return e.Err }

// ErrRefused is wrapped by an executor's error that is a decision (no right, a limit, a state that does not take the action),
// not a failure of the platform: trying again does not help.
var ErrRefused = errors.New("refused")

// ErrRunOver: the run to stop is not the project's current one (answered, failed or stopped already, or never its).
var ErrRunOver = errors.New("the orchestrator run is not active")

// ErrReportOver: the report to stop has ended already.
var ErrReportOver = errors.New("the report is not active")

// ErrStaleRun: the runner's report is not about the project's current run (another fence, runner or state); the
// runner is told to stop it.
var ErrStaleRun = errors.New("stale orchestrator run")
