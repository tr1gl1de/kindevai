package domain

import (
	"errors"
	"strings"
	"time"
)

// Errors of the context.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	// ErrDuplicate: a system post with that idempotency key exists already.
	ErrDuplicate = errors.New("duplicate")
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

// Session is a project's orchestrator chat: one per project, shared by everybody who may use it (not per browser).
type Session struct {
	ID        string
	ProjectID string
	CreatedAt time.Time
}

// Message is one chat line. Seq orders the project's messages (assigned by the store).
type Message struct {
	Seq       int64
	ID        string
	SessionID string
	ProjectID string
	Role      Role
	AuthorID  string // the user for RoleUser
	Text      string
	Key       string // idempotency key of a system post; empty for typed messages
	// AnswersUpTo (assistant only): the reply answers the user messages up to this Seq.
	AnswersUpTo int64
	CreatedAt   time.Time
}

// NewUserMessage validates a message typed by a user.
func NewUserMessage(id string, s Session, authorID, text string, at time.Time) (Message, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > MaxTextLen {
		return Message{}, ErrInvalidMessage
	}
	return Message{ID: id, SessionID: s.ID, ProjectID: s.ProjectID, Role: RoleUser, AuthorID: authorID, Text: text, CreatedAt: at}, nil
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
	ReasonRateLimited      = "rate_limited"
	ReasonNeedsConfirm     = "needs_confirmation"
)

// ActionRecord is the stored decision on one action. Payload is kept (bounded) so the owner sees what was asked;
// PayloadHash is what the audit entry carries.
type ActionRecord struct {
	Seq         int64
	ID          string
	ProjectID   string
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
	CreatedAt               time.Time
	// Result is what running the action reported: the ids a reorder skipped...
	Result string
}

// ErrConflict: the action is not waiting for a decision (decided already, or never held).
var ErrConflict = errors.New("conflict")

// ExecError is an executor's failure with the stable reason the owner sees.
type ExecError struct {
	Reason string
	Err    error
}

func (e *ExecError) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *ExecError) Unwrap() error { return e.Err }

// ErrStaleRun: the runner's report is not about the project's current run (another fence, runner or state); the
// runner is told to stop it.
var ErrStaleRun = errors.New("stale orchestrator run")
