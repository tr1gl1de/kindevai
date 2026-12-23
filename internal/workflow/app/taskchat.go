package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The task chat (KIN-416, KIN-417): anyone with a role in the task's project asks the agent about the task in any
// state. The question and its QUEUED turn — the durable outbox item a runner's CLI answers read-only (dispatch:
// KIN-419) — commit in one transaction with the audit entry. A task answers one question at a time; a turn no runner
// can take now waits QUEUED and the API says why. Limits are the plan chat's: the message length, and one hourly
// budget a user spends on the plan chat, the notes to the agent and the task chat. Attachments are not taken.

// TaskChatRepository stores the task chat on the caller's transaction.
type TaskChatRepository interface {
	// CreateChatMessage inserts a question or an answer; domain.ErrConflict for a request key the author used on the
	// task already or a second answer of a turn.
	CreateChatMessage(ctx context.Context, m domain.ChatMessage) error
	ChatMessage(ctx context.Context, id string) (domain.ChatMessage, error)
	// ChatMessages returns the task's newest limit messages, oldest first; before ("": the newest of all) is the message
	// they come before.
	ChatMessages(ctx context.Context, taskID, before string, limit int) ([]domain.ChatMessage, error)
	ChatQuestionByRequestKey(ctx context.Context, taskID, author, key string) (domain.ChatMessage, error)
	ForgetChatRequestKey(ctx context.Context, messageID string) error
	SetChatQuestionTurn(ctx context.Context, messageID, turnID string) error
	// CreateChatTurn inserts a turn at version 1; domain.ErrConflict when the task has an active turn.
	CreateChatTurn(ctx context.Context, c *domain.ChatTurn) error
	ChatTurn(ctx context.Context, id string) (domain.ChatTurn, error)
	SaveChatTurn(ctx context.Context, c *domain.ChatTurn) error
	// ActiveChatTurn returns the task's QUEUED or RUNNING turn; domain.ErrNotFound.
	ActiveChatTurn(ctx context.Context, taskID string) (domain.ChatTurn, error)
	ChatTurnsOf(ctx context.Context, ids []string) (map[string]domain.ChatTurn, error)
	// ChatTurnTimes returns when the user sent chat turns since `since` (all tasks; every send).
	ChatTurnTimes(ctx context.Context, userID string, since time.Time) ([]time.Time, error)
	// ActiveChatTurns returns at most limit QUEUED or RUNNING turns of every task, oldest first (KIN-419).
	ActiveChatTurns(ctx context.Context, limit int) ([]domain.ChatTurn, error)
}

// Audit event kinds of the task chat.
const (
	KindTaskChatAsked     = "task_chat.asked"
	KindTaskChatRetried   = "task_chat.retried"
	KindTaskChatCancelled = "task_chat.cancelled"
	KindTaskChatLimitHit  = "task_chat.limit_hit"
)

// MaxTaskChatList bounds the messages one task chat response returns.
const MaxTaskChatList = 200

// RoleTaskChat is the routing role whose CLI chain answers the task chat: the planner's (read-only, explains the plan).
const RoleTaskChat = RolePlanner

// ErrTaskChatUnavailable: the task chat is not configured in this process.
var ErrTaskChatUnavailable = errors.New("workflow: task chat not configured")

func (s *Service) taskChatOn() error {
	if s.Chats == nil || s.Discussion == nil {
		return ErrTaskChatUnavailable
	}
	return nil
}

// mayAsk: the Owner and anyone with a role in the task's project; domain.ErrNotFound when p does not see it.
func (s *Service) mayAsk(ctx context.Context, p auth.Principal, t domain.Task) error {
	v, err := s.visible(ctx, p)
	if err != nil {
		return err
	}
	role, ok := v[t.ProjectID]
	switch {
	case !ok:
		return domain.ErrNotFound
	case p.Owner || role == RoleOwner || role == RoleProjectAdmin || role == RoleMember:
		return nil
	}
	return ErrForbidden
}

// TaskChatPosted is a question with its current turn and, while it is QUEUED, why it waits.
type TaskChatPosted struct {
	Message    domain.ChatMessage
	Turn       domain.ChatTurn
	Wait       domain.ChatWait
	WaitDetail string
	Replayed   bool // the same request key brought the question asked before
}

// AskTaskChat stores p's question about the task and queues its answer. requestKey ("": none) makes a retry of the same
// submission get the first question. A limit refuses it with a *domain.LimitError, recorded in the audit log.
func (s *Service) AskTaskChat(ctx context.Context, p auth.Principal, taskID, text, requestKey string) (TaskChatPosted, error) {
	if err := s.taskChatOn(); err != nil {
		return TaskChatPosted{}, err
	}
	if err := validRequestKey(requestKey); err != nil {
		return TaskChatPosted{}, err
	}
	var out TaskChatPosted
	var refused error
	var projectID string
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		projectID = t.ProjectID
		out, refused, err = s.storeQuestion(ctx, p, t, text, requestKey)
		return err
	})
	if err != nil {
		return TaskChatPosted{}, err
	}
	if refused != nil {
		return TaskChatPosted{}, refused
	}
	return s.withWait(ctx, p, projectID, out)
}

// storeQuestion stores the question and its turn in the caller's transaction (see AskTaskChat). A refusal by a limit
// comes back as refused (it is recorded, so the caller commits and then reports it); every other refusal as err.
func (s *Service) storeQuestion(ctx context.Context, p auth.Principal, t domain.Task, text, requestKey string) (out TaskChatPosted, refused, err error) {
	if err := s.mayAsk(ctx, p, t); err != nil {
		return out, nil, err
	}
	now := s.now()
	if done, err := s.askedBefore(ctx, p, t, requestKey, now, &out); done || err != nil {
		return out, nil, err
	}
	if err := s.keyIsFree(ctx, p, t, requestKey, domain.TalkQuestion); err != nil {
		return out, nil, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return out, nil, err
	}
	m, err := domain.NewChatQuestion(s.NewID(), t, p.UserID, text, requestKey, lim, now)
	var le *domain.LimitError
	if errors.As(err, &le) {
		return out, le, s.chatLimitHit(ctx, p, t, le)
	}
	if err != nil {
		return out, nil, err
	}
	if le, err = s.chatSendAllowed(ctx, p, t, lim, now); err != nil {
		return out, nil, err
	} else if le != nil {
		return out, le, nil
	}
	turn := domain.NewChatTurn(s.NewID(), m, p.UserID, 1, now)
	m.TurnID = turn.ID
	if err := s.Chats.CreateChatMessage(ctx, m); err != nil {
		return out, nil, err
	}
	if err := s.Chats.CreateChatTurn(ctx, &turn); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return out, nil, &domain.LimitError{Code: domain.LimitAnswerInFlight}
		}
		return out, nil, err
	}
	return TaskChatPosted{Message: m, Turn: turn}, nil, s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskChatAsked,
		ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID, "turn": turn.ID, "state": string(t.State),
			"chars": strconv.Itoa(len([]rune(m.Text)))}})
}

// askedBefore fills out with the question an earlier try of the same submission stored, while its key counts; a key
// past its window is let go of.
func (s *Service) askedBefore(ctx context.Context, p auth.Principal, t domain.Task, key string, now time.Time, out *TaskChatPosted) (bool, error) {
	if key == "" {
		return false, nil
	}
	m, err := s.Chats.ChatQuestionByRequestKey(ctx, t.ID, p.UserID, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	case !requestkey.Live(m.CreatedAt, now):
		return false, s.Chats.ForgetChatRequestKey(ctx, m.ID)
	}
	turn, err := s.Chats.ChatTurn(ctx, m.TurnID)
	if err != nil {
		return false, err
	}
	*out = TaskChatPosted{Message: m, Turn: turn, Replayed: true}
	return true, nil
}

// chatSendAllowed applies one answer at a time per task and the user's hourly budget (shared with the plan chat and
// the notes to the agent); a refusal is audited and returned as the *domain.LimitError.
func (s *Service) chatSendAllowed(ctx context.Context, p auth.Principal, t domain.Task, lim domain.DiscussionLimits, now time.Time) (*domain.LimitError, error) {
	_, err := s.Chats.ActiveChatTurn(ctx, t.ID)
	inFlight := err == nil
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	recent, err := s.hourlySends(ctx, p.UserID, now.Add(-time.Hour))
	if err != nil {
		return nil, err
	}
	perTask := lim
	perTask.MaxMessagesPerPlan = 1 // no per-task count: the chat lasts the task's life (Check sees 0)
	var le *domain.LimitError
	if err := perTask.Check(inFlight, 0, recent, now); errors.As(err, &le) {
		return le, s.chatLimitHit(ctx, p, t, le)
	}
	return nil, nil
}

// hourlySends are the times userID sent something since `since` that the one hourly budget counts: plan chat turns,
// notes to the agent and task chat turns, whichever of them this process has on.
func (s *Service) hourlySends(ctx context.Context, userID string, since time.Time) ([]time.Time, error) {
	var out []time.Time
	if s.Discussion != nil {
		turns, err := s.Discussion.UserTurnTimes(ctx, userID, since)
		if err != nil {
			return nil, err
		}
		out = append(out, turns...)
	}
	if s.AgentNotes != nil {
		notes, err := s.AgentNotes.AgentNoteTimes(ctx, userID, since)
		if err != nil {
			return nil, err
		}
		out = append(out, notes...)
	}
	if s.Chats != nil {
		chats, err := s.Chats.ChatTurnTimes(ctx, userID, since)
		if err != nil {
			return nil, err
		}
		out = append(out, chats...)
	}
	return out, nil
}

func (s *Service) chatLimitHit(ctx context.Context, p auth.Principal, t domain.Task, le *domain.LimitError) error {
	return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskChatLimitHit, ProjectID: t.ProjectID,
		Subject: "task:" + t.ID, Details: map[string]string{"limit": le.Code, "value": strconv.Itoa(le.Limit)}})
}

// chatQuestion loads a question of the task and its current turn.
func (s *Service) chatQuestion(ctx context.Context, t domain.Task, messageID string) (domain.ChatMessage, domain.ChatTurn, error) {
	m, err := s.Chats.ChatMessage(ctx, messageID)
	if err != nil {
		return m, domain.ChatTurn{}, err
	}
	if m.TaskID != t.ID || m.Role != domain.RoleUser {
		return m, domain.ChatTurn{}, domain.ErrNotFound
	}
	turn, err := s.Chats.ChatTurn(ctx, m.TurnID)
	return m, turn, err
}

// RetryTaskChat sends a question whose turn FAILED again, as its next turn: by anyone who may ask, within the hourly
// budget, while the task has no other active turn.
func (s *Service) RetryTaskChat(ctx context.Context, p auth.Principal, taskID, messageID string) (TaskChatPosted, error) {
	if err := s.taskChatOn(); err != nil {
		return TaskChatPosted{}, err
	}
	var out TaskChatPosted
	var refused error
	var projectID string
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		if err := s.mayAsk(ctx, p, t); err != nil {
			return err
		}
		projectID = t.ProjectID
		m, prev, err := s.chatQuestion(ctx, t, messageID)
		if err != nil {
			return err
		}
		now := s.now()
		next, err := prev.Retry(s.NewID(), p.UserID, now)
		if err != nil {
			return err
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		if le, err := s.chatSendAllowed(ctx, p, t, lim, now); err != nil || le != nil {
			if le != nil {
				refused = le
			}
			return err
		}
		if err := s.Chats.CreateChatTurn(ctx, &next); err != nil {
			if errors.Is(err, domain.ErrConflict) {
				return &domain.LimitError{Code: domain.LimitAnswerInFlight}
			}
			return err
		}
		if err := s.Chats.SetChatQuestionTurn(ctx, m.ID, next.ID); err != nil {
			return err
		}
		m.TurnID = next.ID
		out = TaskChatPosted{Message: m, Turn: next}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskChatRetried, ProjectID: t.ProjectID,
			Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID, "turn": next.ID, "number": strconv.Itoa(next.Number)}})
	})
	if err != nil {
		return TaskChatPosted{}, err
	}
	if refused != nil {
		return TaskChatPosted{}, refused
	}
	return s.withWait(ctx, p, projectID, out)
}

// CancelTaskChat takes back a question whose turn is QUEUED or RUNNING: its author or a manager of the project.
func (s *Service) CancelTaskChat(ctx context.Context, p auth.Principal, taskID, messageID string) (domain.ChatTurn, error) {
	if err := s.taskChatOn(); err != nil {
		return domain.ChatTurn{}, err
	}
	var out domain.ChatTurn
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		if err := s.mayAsk(ctx, p, t); err != nil {
			return err
		}
		m, turn, err := s.chatQuestion(ctx, t, messageID)
		if err != nil {
			return err
		}
		if m.Author != p.UserID {
			if err := s.mayManage(ctx, p, t.ProjectID); err != nil {
				return err
			}
		}
		running, runner, fence := turn.State == domain.ChatRunning, turn.RunnerID, turn.Fence
		if err := turn.Cancel(s.now()); err != nil {
			return err
		}
		if err := s.Chats.SaveChatTurn(ctx, &turn); err != nil {
			return err
		}
		if running && s.Dispatcher != nil { // KIN-419: its CLI is stopped; a late answer is stale
			if err := s.Dispatcher.Cancel(ctx, runner, turn.StepID(), fence, CancelReasonCancelled); err != nil {
				return err
			}
		}
		out = turn
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskChatCancelled, ProjectID: t.ProjectID,
			Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID, "turn": turn.ID}})
	})
	return out, err
}

// TaskChatEntry is a message with, for a question, its current turn.
type TaskChatEntry struct {
	Message domain.ChatMessage
	Turn    *domain.ChatTurn // questions only
	// Tools are the calls of the turn that wrote an answer (KIN-497): the newest MaxToolTurns answers only; nil: none.
	Tools *domain.ToolCalls
}

// TaskChatThread is a task's chat as its readers see it.
type TaskChatThread struct {
	Messages []TaskChatEntry // the newest MaxTaskChatList, oldest first
	Earlier  bool            // there are older messages than these
	Active   *domain.ChatTurn
	// Wait says why the active turn is QUEUED ("" while a runner can take it or it runs); WaitDetail is routing's own
	// words (they name runners), for the Owner and the project's managers only.
	Wait       domain.ChatWait
	WaitDetail string
	CanAsk     bool
	Limits     domain.DiscussionLimits
	// Review is the review card while the merge into dev waits for the Owner (KIN-516); nil otherwise.
	Review *ReviewCard
}

// TaskChat returns the task's chat to anyone who sees the task (domain.ErrNotFound otherwise).
func (s *Service) TaskChat(ctx context.Context, p auth.Principal, taskID string) (TaskChatThread, error) {
	return s.TaskChatPage(ctx, p, taskID, "")
}

// newest cuts a list read with one more than the limit asked for, oldest first, and says whether there was more.
func newest[T any](all []T, limit int) ([]T, bool) {
	if len(all) <= limit {
		return all, false
	}
	return all[len(all)-limit:], true
}

// TaskChatPage is TaskChat; with before, a message of the task's chat, it is the page of its messages before that one, and
// nothing about now: neither the turn at work nor the review (domain.ErrNotFound: no such message).
func (s *Service) TaskChatPage(ctx context.Context, p auth.Principal, taskID, before string) (TaskChatThread, error) {
	if err := s.taskChatOn(); err != nil {
		return TaskChatThread{}, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return TaskChatThread{}, err
	}
	switch err := s.mayAsk(ctx, p, t); {
	case err == nil:
	case errors.Is(err, ErrForbidden):
	default:
		return TaskChatThread{}, err
	}
	var out TaskChatThread
	out.CanAsk = s.mayAsk(ctx, p, t) == nil
	if before != "" {
		if m, err := s.Chats.ChatMessage(ctx, before); err != nil {
			return out, err
		} else if m.TaskID != t.ID {
			return out, domain.ErrNotFound
		}
	}
	msgs, err := s.Chats.ChatMessages(ctx, t.ID, before, MaxTaskChatList+1)
	if err != nil {
		return out, err
	}
	msgs, out.Earlier = newest(msgs, MaxTaskChatList)
	var ids []string
	withTools := map[string]bool{} // the newest MaxToolTurns answers show their turn's tool calls (KIN-497)
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		switch {
		case m.TurnID == "":
		case m.Role == domain.RoleUser:
			ids = append(ids, m.TurnID)
		case m.Role == domain.RoleAssistant && s.Tools != nil && len(withTools) < MaxToolTurns:
			ids = append(ids, m.TurnID)
			withTools[m.ID] = true
		}
	}
	turns, err := s.Chats.ChatTurnsOf(ctx, ids)
	if err != nil {
		return out, err
	}
	out.Messages = make([]TaskChatEntry, 0, len(msgs))
	for _, m := range msgs {
		e := TaskChatEntry{Message: m}
		if c, ok := turns[m.TurnID]; ok && m.Role == domain.RoleUser {
			e.Turn = &c
		} else if ok && withTools[m.ID] {
			if e.Tools, err = s.toolCalls(ctx, c.StepID(), c.Fence, false); err != nil {
				return out, err
			}
		}
		out.Messages = append(out.Messages, e)
	}
	if out.Limits, err = s.Discussion.DiscussionLimits(ctx); err != nil || before != "" {
		return out, err
	}
	active, err := s.Chats.ActiveChatTurn(ctx, t.ID)
	switch {
	case err == nil:
		out.Active = &active
		if active.State == domain.ChatQueued {
			if out.Wait, out.WaitDetail, err = s.chatWait(ctx, t.ProjectID); err != nil {
				return out, err
			}
			if out.WaitDetail, err = s.waitDetailFor(ctx, p, t.ProjectID, out.WaitDetail); err != nil {
				return out, err
			}
		}
	case !errors.Is(err, domain.ErrNotFound):
		return out, err
	}
	out.Review, err = s.reviewCard(ctx, t)
	return out, err
}

func (s *Service) withWait(ctx context.Context, p auth.Principal, projectID string, out TaskChatPosted) (TaskChatPosted, error) {
	if out.Turn.State != domain.ChatQueued {
		return out, nil
	}
	var err error
	if out.Wait, out.WaitDetail, err = s.chatWait(ctx, projectID); err != nil {
		return out, err
	}
	out.WaitDetail, err = s.waitDetailFor(ctx, p, projectID, out.WaitDetail)
	return out, err
}

// waitDetailFor keeps routing's free-text detail (it names runners and their CLIs) for the Owner and the project's
// managers; everyone else gets the wait code alone, which the UI words.
func (s *Service) waitDetailFor(ctx context.Context, p auth.Principal, projectID, detail string) (string, error) {
	switch err := s.mayManage(ctx, p, projectID); {
	case err == nil:
		return detail, nil
	case errors.Is(err, ErrForbidden), errors.Is(err, domain.ErrNotFound):
		return "", nil
	default:
		return "", err
	}
}

// chatWait says why a queued turn of the project would not start now: routing's answer for the chat's CLI chain over
// the project's online runners and their load.
func (s *Service) chatWait(ctx context.Context, projectID string) (domain.ChatWait, string, error) {
	if s.Runners == nil {
		return domain.ChatWaitNoRunner, "", nil
	}
	all, err := s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return "", "", fmt.Errorf("runners of project %s: %w", projectID, err)
	}
	cands := chatCandidates(all)
	if len(all) > 0 && len(cands) == 0 { // KIN-419: only an updated runner answers
		return domain.ChatWaitNoRunner, DetailNoChatRunner, nil
	}
	var route AgentRoute
	if s.Agents != nil {
		if route, err = s.Agents.Route(ctx, projectID, RoleTaskChat, ""); err != nil {
			return "", "", fmt.Errorf("routing the task chat: %w", err)
		}
	}
	chain := len(route.Chain) > 0
	var why domain.Reason
	if len(cands) > 0 && chain {
		held, err := s.chatHeld(ctx)
		if err != nil {
			return "", "", err
		}
		_, _, why, _ = domain.PickRoute(cands, nil, held, route.Chain, route.Cooling, route.NearLimit)
	}
	w := domain.ChatWaitFor(len(cands), chain, why)
	detail := why.Detail
	if w == domain.ChatWaitNoAgent && detail == "" {
		detail = route.Blocked
	}
	return w, detail, nil
}
