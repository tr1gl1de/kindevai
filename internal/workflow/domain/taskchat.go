package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// The task chat (KIN-416, KIN-417): someone with access to a task asks the agent about it in any state — why it did
// something, how, what is left. Every question is answered by a turn: the durable outbox item a runner's AI CLI takes
// (read-only, KIN-418/KIN-419). The question and its first turn are stored in one transaction; a turn that finds no
// runner waits QUEUED and says why. Asking never changes the task, its plan or its code. Questions and answers are
// untrusted text.

// ChatTurnState is where a turn is.
type ChatTurnState string

const (
	ChatQueued    ChatTurnState = "QUEUED"    // waits for a runner
	ChatRunning   ChatTurnState = "RUNNING"   // a runner's CLI answers it
	ChatAnswered  ChatTurnState = "ANSWERED"  // the answer is stored
	ChatFailed    ChatTurnState = "FAILED"    // no answer (Reason says why); it may be sent again
	ChatCancelled ChatTurnState = "CANCELLED" // the asker or a manager took it back
)

// Valid reports a known state.
func (s ChatTurnState) Valid() bool {
	switch s {
	case ChatQueued, ChatRunning, ChatAnswered, ChatFailed, ChatCancelled:
		return true
	}
	return false
}

// Active: the turn is not over (a task has at most one active turn).
func (s ChatTurnState) Active() bool { return s == ChatQueued || s == ChatRunning }

// ChatMessage is a question (RoleUser) or an answer (RoleAssistant) of a task's chat.
type ChatMessage struct {
	ID         string
	TaskID     string
	Role       MessageRole
	Author     string // the user id; agent/<cli> for an answer
	Text       string // untrusted text
	RequestKey string // questions: the client's key of the submission (KIN-397), "" without one
	TurnID     string // questions: the current turn; answers: the turn that answered
	ReplyTo    string // answers: the question
	Agent      string // answers: the CLI and model that answered, what they spent and the CLI's time
	Model      string
	Usage      AgentUsage
	Work       time.Duration
	// FreshSession: answers whose CLI could not resume the session it was given and started anew (KIN-421).
	FreshSession bool
	CreatedAt    time.Time
}

// NewChatQuestion validates a question about t: trimmed, not empty, at most lim.MaxMessageChars characters (a
// LimitError otherwise). Every task state takes one.
func NewChatQuestion(id string, t Task, author, text, requestKey string, lim DiscussionLimits, now time.Time) (ChatMessage, error) {
	text = seenText(text) // KIN-620: what was pasted and cannot be seen is not sent
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return ChatMessage{}, invalid("text", "text_required")
	}
	if utf8.RuneCountInString(text) > lim.MaxMessageChars {
		return ChatMessage{}, &LimitError{Code: LimitMessageTooLong, Limit: lim.MaxMessageChars}
	}
	return ChatMessage{ID: id, TaskID: t.ID, Role: RoleUser, Author: author, Text: text, RequestKey: requestKey, CreatedAt: now}, nil
}

// ChatAuthor is the author of what a CLI answered.
func ChatAuthor(agent string) string { return "agent/" + agent }

// NewChatAnswer is the answer of turn, bounded to MaxAnswerBytes.
func NewChatAnswer(id string, turn ChatTurn, agent, model, text string, usage AgentUsage, work time.Duration, now time.Time) ChatMessage {
	return ChatMessage{ID: id, TaskID: turn.TaskID, Role: RoleAssistant, Author: ChatAuthor(agent), Text: cutUTF8(plaintext.Clean(text), MaxAnswerBytes),
		TurnID: turn.ID, ReplyTo: turn.MessageID, Agent: agent, Model: model, Usage: usage, Work: max(0, work), CreatedAt: now}
}

// ChatTurn is one send of a question: the outbox item a runner answers. Number counts the question's sends (1 first).
type ChatTurn struct {
	ID        string
	TaskID    string
	MessageID string
	CreatedBy string // who sent it (the hourly limit counts sends)
	Number    int
	State     ChatTurnState
	Reason    string // FAILED: why
	RunnerID  string // RUNNING and after: the runner and CLI, under the fencing token of its assignment
	Agent     string
	Fence     int64
	CreatedAt time.Time
	UpdatedAt time.Time
	StartedAt *time.Time
	EndedAt   *time.Time
	Version   int64
}

// NewChatTurn queues send number of question m by `by`.
func NewChatTurn(id string, m ChatMessage, by string, number int, now time.Time) ChatTurn {
	return ChatTurn{ID: id, TaskID: m.TaskID, MessageID: m.ID, CreatedBy: by, Number: number, State: ChatQueued,
		CreatedAt: now, UpdatedAt: now}
}

func (c *ChatTurn) need(s ...ChatTurnState) error {
	for _, x := range s {
		if c.State == x {
			return nil
		}
	}
	return fmt.Errorf("chat turn %s is %s: %w", c.ID, c.State, ErrInvalidTransition)
}

func (c *ChatTurn) end(s ChatTurnState, now time.Time) {
	at := now
	c.State, c.EndedAt, c.UpdatedAt = s, &at, now
}

// Start records the runner and CLI that answer it under the next fencing token: QUEUED → RUNNING. Every dispatch
// gets its own token, so whatever an earlier assignment of the turn reports is stale (KIN-419).
func (c *ChatTurn) Start(runnerID, agent string, now time.Time) error {
	if err := c.need(ChatQueued); err != nil {
		return err
	}
	at := now
	c.State, c.RunnerID, c.Agent, c.Fence, c.StartedAt, c.UpdatedAt = ChatRunning, runnerID, agent, c.Fence+1, &at, now
	return nil
}

// Requeue returns a RUNNING turn whose CLI never ran to the queue (the runner could not verify its network sandbox,
// or the CLI is at its usage limit): RUNNING → QUEUED. The fence stays; the next Start moves past it.
func (c *ChatTurn) Requeue(now time.Time) error {
	if err := c.need(ChatRunning); err != nil {
		return err
	}
	c.State, c.RunnerID, c.Agent, c.StartedAt, c.UpdatedAt = ChatQueued, "", "", nil, now
	return nil
}

// Answer records that its answer is stored: RUNNING → ANSWERED.
func (c *ChatTurn) Answer(now time.Time) error {
	if err := c.need(ChatRunning); err != nil {
		return err
	}
	c.end(ChatAnswered, now)
	return nil
}

// Fail records why there is no answer: QUEUED or RUNNING → FAILED.
func (c *ChatTurn) Fail(reason string, now time.Time) error {
	if err := c.need(ChatQueued, ChatRunning); err != nil {
		return err
	}
	c.Reason = cutUTF8(strings.TrimSpace(reason), MaxReasonLen)
	c.end(ChatFailed, now)
	return nil
}

// Cancel takes the question back: QUEUED or RUNNING → CANCELLED (a running CLI is stopped by the dispatcher; its late
// answer is stale).
func (c *ChatTurn) Cancel(now time.Time) error {
	if err := c.need(ChatQueued, ChatRunning); err != nil {
		return err
	}
	c.end(ChatCancelled, now)
	return nil
}

// Retry sends the question of a FAILED turn again: its next turn, QUEUED.
func (c *ChatTurn) Retry(id, by string, now time.Time) (ChatTurn, error) {
	if err := c.need(ChatFailed); err != nil {
		return ChatTurn{}, err
	}
	return ChatTurn{ID: id, TaskID: c.TaskID, MessageID: c.MessageID, CreatedBy: by, Number: c.Number + 1, State: ChatQueued,
		CreatedAt: now, UpdatedAt: now}, nil
}

// ChatWait says why a queued turn does not start now ("": a runner can take it).
type ChatWait string

const (
	ChatWaitNone     ChatWait = ""
	ChatWaitNoRunner ChatWait = "no_runner" // no online runner of the project (with an enabled CLI)
	ChatWaitNoAgent  ChatWait = "no_agent"  // no AI CLI is enabled for answering
	ChatWaitCLILimit ChatWait = "cli_limit" // every runner's CLI is at its usage limit
	ChatWaitBusy     ChatWait = "busy"      // every runner that could answer is at its parallel limit
)

// ChatWaitFor classifies routing's answer for a queued turn: online the project's online runners, chain whether an AI
// CLI is permitted, why the reason PickRoute gave (zero when it found a runner).
func ChatWaitFor(online int, chain bool, why Reason) ChatWait {
	switch {
	case online == 0:
		return ChatWaitNoRunner
	case !chain || why.Code == WaitAgent:
		return ChatWaitNoAgent
	case why.Code == WaitCLILimit:
		return ChatWaitCLILimit
	case why.Code == WaitRunner && why.Detail == DetailRunnersAtLimit:
		return ChatWaitBusy
	case why.Code == WaitRunner:
		return ChatWaitNoRunner
	}
	return ChatWaitNone
}

// The per-answer cap of a chat turn (KIN-417 owner default: 5 minutes, 200k tokens), set with the discussion limits.
const (
	DefaultChatAnswerTimeout = 5 * time.Minute
	DefaultChatAnswerTokens  = 200_000
	// A QUEUED turn no runner took within the queue timeout FAILS with its wait reason (KIN-419: default 1 hour).
	DefaultChatQueueTimeout = time.Hour
	MinChatQueueTimeout     = 5 * time.Minute
	MaxChatQueueTimeout     = 7 * 24 * time.Hour
	MinChatAnswerTokens     = 1000
	MaxChatAnswerTokens     = 5_000_000
)
