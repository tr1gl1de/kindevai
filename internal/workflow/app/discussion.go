package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The plan discussion (KIN-43). The Owner or a project admin writes about the task's current plan revision; the
// message is stored PENDING with a planning run of kind discussion, which the scheduler hands to the planner role's
// CLI like a planner attempt (execution.assign through the runner's durable command log — the plan.discuss command
// of the spec), preferring the runner and CLI that hold the planner's native session (resumed) and otherwise
// starting a fresh session told the plan, the context package and the bounded history. The answer arrives with
// execution.completed (fenced: a repeated delivery is stale and stores nothing twice); a ```json plan in it goes
// through SubmitPlan — validation, the Policy Evaluator, a new immutable revision, the old approvals retired.

// DiscussionRepository stores the plan discussion on the caller's transaction.
type DiscussionRepository interface {
	// CreateMessage inserts a message at version 1; domain.ErrConflict when the turn already has an answer.
	CreateMessage(ctx context.Context, m *domain.DiscussionMessage) error
	Message(ctx context.Context, id string) (domain.DiscussionMessage, error)
	SaveMessage(ctx context.Context, m *domain.DiscussionMessage) error
	// Messages returns the task's newest limit messages, oldest first; before ("": the newest of all) is the message they
	// come before.
	Messages(ctx context.Context, taskID, before string, limit int) ([]domain.DiscussionMessage, error)
	CountUserMessages(ctx context.Context, taskID string) (int, error)
	// UserTurnTimes returns when the user's chat turns started since `since` (all tasks): every send of a message,
	// each send again of a failed one too (KIN-385).
	UserTurnTimes(ctx context.Context, userID string, since time.Time) ([]time.Time, error)
	// MessageByRequestKey finds the author's message on the task that came with key (KIN-430); domain.ErrNotFound.
	MessageByRequestKey(ctx context.Context, taskID, author, key string) (domain.DiscussionMessage, error)
	// ForgetMessageRequestKey lets go of a message's request key (past its window).
	ForgetMessageRequestKey(ctx context.Context, messageID string) error
	DiscussionLimits(ctx context.Context) (domain.DiscussionLimits, error) // the defaults until the Owner sets them
	SetDiscussionLimits(ctx context.Context, l domain.DiscussionLimits, by string, now time.Time) error
}

// AuditLog records audit events in the caller's transaction (KIN-16).
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// Audit event kinds of the plan discussion.
const (
	KindDiscussionMessageSent     = "plan_discussion.message_sent"
	KindDiscussionCancelled       = "plan_discussion.cancelled"
	KindDiscussionAnswered        = "plan_discussion.answered"
	KindDiscussionRevisionCreated = "plan_discussion.revision_created"
	KindDiscussionLimitHit        = "plan_discussion.limit_hit"
	KindDiscussionLimitsChanged   = "plan_discussion.limits_changed"
)

// MaxDiscussionList bounds the messages one discussion response returns.
const MaxDiscussionList = 200

// ErrDiscussionUnavailable: the plan discussion is not configured in this process.
var ErrDiscussionUnavailable = errors.New("workflow: plan discussion not configured")

func (s *Service) discussionOn() error {
	if s.Planning == nil || s.Discussion == nil {
		return ErrDiscussionUnavailable
	}
	return nil
}

// discussable: a task with a plan that may still change (READY or AWAITING_APPROVAL, or RUNNING: KIN-534).
func discussable(t domain.Task) error {
	if t.PlanRevision == 0 || t.State != domain.TaskReady && t.State != domain.TaskAwaitingApproval && t.State != domain.TaskRunning {
		return fmt.Errorf("task %s: discuss the plan in %s: %w", t.ID, t.State, domain.ErrInvalidTransition)
	}
	return nil
}

func (s *Service) record(ctx context.Context, e auditapp.Entry) error {
	if s.Audit == nil {
		return nil
	}
	return s.Audit.Record(ctx, e)
}

// PostMessage stores the user's message about the task's current plan revision and queues the AI's answer. Only
// the managers and the member who created the task write (ErrForbidden; domain.ErrNotFound for a project p does not see). A
// limit refuses the message with a *domain.LimitError, recorded in the audit log.
func (s *Service) PostMessage(ctx context.Context, p auth.Principal, taskID, text string, attachments ...string) (domain.DiscussionMessage, error) {
	m, _, err := s.PostMessageKeyed(ctx, p, taskID, text, "", attachments...)
	return m, err
}

// PostMessageKeyed is PostMessage with the request key of the draft (KIN-430; "": none): while the key counts, a retry
// of the same submission gets the message the first try stored (replayed) instead of a second one, before any limit.
func (s *Service) PostMessageKeyed(ctx context.Context, p auth.Principal, taskID, text, requestKey string, attachments ...string) (domain.DiscussionMessage, bool, error) {
	return s.postMessage(ctx, p, taskID, text, requestKey, false, attachments...)
}

// postMessage is PostMessageKeyed; decisionAnswer marks the owner's answer to the planner's own question (KIN-518):
// it does not count toward the task's message limit, while the hourly limit still applies.
func (s *Service) postMessage(ctx context.Context, p auth.Principal, taskID, text, requestKey string, decisionAnswer bool,
	attachments ...string) (domain.DiscussionMessage, bool, error) {
	if err := s.discussionOn(); err != nil {
		return domain.DiscussionMessage{}, false, err
	}
	if err := validRequestKey(requestKey); err != nil {
		return domain.DiscussionMessage{}, false, err
	}
	var out domain.DiscussionMessage
	var refused error
	replayed := false
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		out, replayed, refused, err = s.storeMessage(ctx, p, t, text, requestKey, decisionAnswer, attachments)
		return err
	})
	if err != nil {
		return domain.DiscussionMessage{}, false, err
	}
	if refused != nil {
		return domain.DiscussionMessage{}, false, refused
	}
	return out, replayed, nil
}

// storeMessage stores the message and queues its answer in the caller's transaction (see postMessage). A refusal by a
// limit comes back as refused (it is recorded, so the caller commits and then reports it); every other refusal as err.
func (s *Service) storeMessage(ctx context.Context, p auth.Principal, t domain.Task, text, requestKey string, decisionAnswer bool,
	attachments []string) (out domain.DiscussionMessage, replayed bool, refused, err error) {
	if err := s.mayWork(ctx, p, t); err != nil {
		return out, false, nil, err
	}
	now := s.now()
	// Before the task's state (KIN-435): a message whose answer was lost is given back even when the plan was fixed since.
	if requestKey != "" {
		before, err := s.Discussion.MessageByRequestKey(ctx, t.ID, p.UserID, requestKey)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return out, false, nil, err
		case requestkey.Live(before.CreatedAt, now):
			return before, true, nil, nil
		default:
			if err := s.Discussion.ForgetMessageRequestKey(ctx, before.ID); err != nil {
				return out, false, nil, err
			}
		}
	}
	if err := s.keyIsFree(ctx, p, t, requestKey, domain.TalkPlan); err != nil {
		return out, false, nil, err
	}
	if err := discussable(t); err != nil {
		return out, false, nil, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return out, false, nil, err
	}
	files, err := s.draftsToSend(ctx, p, t, attachments)
	if err != nil {
		return out, false, nil, err
	}
	m, err := domain.NewUserMessageWithAttachments(s.NewID(), t.ID, p.UserID, t.PlanRevision, text, len(files), lim, now)
	var le *domain.LimitError
	if errors.As(err, &le) {
		return out, false, le, s.limitHit(ctx, p, t, le)
	}
	if err != nil {
		return out, false, nil, err
	}
	prev, inFlight, err := s.turnInFlight(ctx, t.ID)
	if err != nil {
		return out, false, nil, err
	}
	n, err := s.Discussion.CountUserMessages(ctx, t.ID)
	if err != nil {
		return out, false, nil, err
	}
	recent, err := s.hourlySends(ctx, p.UserID, now.Add(-time.Hour))
	if err != nil {
		return out, false, nil, err
	}
	if decisionAnswer {
		n = 0
	}
	if err := lim.Check(inFlight, n, recent, now); errors.As(err, &le) {
		return out, false, le, s.limitHit(ctx, p, t, le)
	}
	if err := s.startedBy(ctx, t, p.UserID); err != nil {
		return out, false, nil, err
	}
	run := domain.NewDiscussionRun(s.NewID(), t.ID, m.ID, p.UserID, prev, now)
	m.RunID = run.ID
	m.RequestKey = requestKey
	if err := s.Discussion.CreateMessage(ctx, &m); err != nil {
		return out, false, nil, err
	}
	if len(files) > 0 {
		ids := make([]string, len(files))
		for i, f := range files {
			ids[i] = f.ID
		}
		if err := s.Attachments.BindAttachments(ctx, ids, m.ID); err != nil {
			return out, false, nil, err
		}
	}
	if err := s.Planning.CreatePlanningRun(ctx, &run); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return out, false, nil, &domain.LimitError{Code: domain.LimitAnswerInFlight}
		}
		return out, false, nil, err
	}
	return m, false, nil, s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionMessageSent,
		ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID,
			"revision": strconv.Itoa(m.PlanRevision), "chars": strconv.Itoa(len([]rune(m.Text))),
			"attachments": strconv.Itoa(len(files))}})
}

// RetryMessage sends the task's latest user message again when it FAILED (a new turn). It is no new message of
// the plan, but a send within the user's hourly limit.
func (s *Service) RetryMessage(ctx context.Context, p auth.Principal, taskID, messageID string) (domain.DiscussionMessage, error) {
	if err := s.discussionOn(); err != nil {
		return domain.DiscussionMessage{}, err
	}
	var out domain.DiscussionMessage
	var refused error
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, lim, err := s.discussionTask(ctx, p, taskID)
		if err != nil {
			return err
		}
		m, err := s.Discussion.Message(ctx, messageID)
		if err != nil {
			return err
		}
		if m.TaskID != t.ID || m.Role != domain.RoleUser {
			return domain.ErrNotFound
		}
		prev, inFlight, err := s.turnInFlight(ctx, t.ID)
		if err != nil {
			return err
		}
		now := s.now()
		latest, err := s.Discussion.Messages(ctx, t.ID, "", MaxDiscussionList)
		if err != nil {
			return err
		}
		for i := len(latest) - 1; i >= 0; i-- {
			if latest[i].Role == domain.RoleUser {
				if latest[i].ID != m.ID {
					return fmt.Errorf("only the latest message may be sent again: %w", domain.ErrInvalidTransition)
				}
				break
			}
		}
		recent, err := s.hourlySends(ctx, p.UserID, now.Add(-time.Hour))
		if err != nil {
			return err
		}
		var le *domain.LimitError
		if err := lim.Check(inFlight, 0, recent, now); errors.As(err, &le) {
			refused = le
			return s.limitHit(ctx, p, t, le)
		}
		if err := s.startedBy(ctx, t, p.UserID); err != nil {
			return err
		}
		run := domain.NewDiscussionRun(s.NewID(), t.ID, m.ID, p.UserID, prev, now)
		if err := m.Resend(run.ID, now); err != nil {
			return err
		}
		if err := s.Discussion.SaveMessage(ctx, &m); err != nil {
			return err
		}
		if err := s.Planning.CreatePlanningRun(ctx, &run); err != nil {
			return err
		}
		out = m
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionMessageSent,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID,
				"revision": strconv.Itoa(m.PlanRevision), "resent": "true"}})
	})
	if err != nil {
		return domain.DiscussionMessage{}, err
	}
	if refused != nil {
		return domain.DiscussionMessage{}, refused
	}
	return out, nil
}

// CancelMessage stops the answer to a user message that waits (PENDING) or runs (DELIVERED): its author or a manager
// of the project (KIN-459). The planner run is cancelled, a running CLI is told to stop, the message ends CANCELLED.
func (s *Service) CancelMessage(ctx context.Context, p auth.Principal, taskID, messageID string) (domain.DiscussionMessage, error) {
	if err := s.discussionOn(); err != nil {
		return domain.DiscussionMessage{}, err
	}
	var out domain.DiscussionMessage
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		m, err := s.Discussion.Message(ctx, messageID)
		if err != nil {
			return err
		}
		if m.TaskID != t.ID || m.Role != domain.RoleUser {
			return domain.ErrNotFound
		}
		if m.Author == p.UserID {
			err = s.mayWork(ctx, p, t)
		} else {
			err = s.mayManage(ctx, p, t.ProjectID)
		}
		if err != nil {
			return err
		}
		now := s.now()
		if err := m.Cancel(now); err != nil {
			return err
		}
		if err := s.Discussion.SaveMessage(ctx, &m); err != nil {
			return err
		}
		if run, err := s.Planning.PlanningRun(ctx, m.RunID); err == nil && run.Kind == domain.PlanningKindDiscussion && run.State.Active() {
			running := run.State == domain.PlanningRunning
			if err := run.Cancel("cancelled by "+p.UserID, now); err != nil {
				return err
			}
			if err := s.Planning.SavePlanningRun(ctx, &run); err != nil {
				return err
			}
			if running && s.Dispatcher != nil {
				if err := s.Dispatcher.Cancel(ctx, run.RunnerID, run.StepID(), run.Fence, CancelReasonCancelled); err != nil {
					return err
				}
			}
		} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		out = m
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionCancelled, ProjectID: t.ProjectID,
			Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID, "run": m.RunID}})
	})
	return out, err
}

// discussionTask loads a task p may write about and the limits.
func (s *Service) discussionTask(ctx context.Context, p auth.Principal, taskID string) (domain.Task, domain.DiscussionLimits, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return t, domain.DiscussionLimits{}, err
	}
	if err := s.mayWork(ctx, p, t); err != nil {
		return t, domain.DiscussionLimits{}, err
	}
	if err := discussable(t); err != nil {
		return t, domain.DiscussionLimits{}, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	return t, lim, err
}

// turnInFlight returns the task's latest planning run and whether it (a planner run or a chat turn) is active.
func (s *Service) turnInFlight(ctx context.Context, taskID string) (domain.PlanningRun, bool, error) {
	prev, err := s.Planning.LatestPlanningRun(ctx, taskID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.PlanningRun{}, false, nil
	}
	return prev, err == nil && prev.State.Active(), err
}

func (s *Service) limitHit(ctx context.Context, p auth.Principal, t domain.Task, le *domain.LimitError) error {
	return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionLimitHit, ProjectID: t.ProjectID,
		Subject: "task:" + t.ID, Details: map[string]string{"limit": le.Code, "value": strconv.Itoa(le.Limit)}})
}

// DiscussionThread is a task's plan discussion as its readers see it.
type DiscussionThread struct {
	Messages []domain.DiscussionMessage // the newest MaxDiscussionList, oldest first
	Earlier  bool                       // there are older messages than these
	Limits   domain.DiscussionLimits
	CanWrite bool // p may write and the task's plan may change now
	// Running is the attempt that works on it now (nil: none runs yet), to follow its thinking (KIN-371).
	Running  *RunningAttempt
	InFlight bool // an answer (or a planner run) is in progress: no new message until it ends
	Used     int  // the task's user messages (against Limits.MaxMessagesPerPlan)
	Session  bool // the planner's native session exists (a turn resumes it where it lives)
	// Attachments are the sent attachments by message id (KIN-123); Drafts the reader's own drafts for the task.
	Attachments map[string][]domain.Attachment
	Drafts      []domain.Attachment
	// AttachmentLimits are the limits a new message's attachments must keep (zero when attachments are off).
	AttachmentLimits domain.AttachmentLimits
	// CanDeleteAttachments: p manages the project and may delete sent attachments (KIN-229).
	CanDeleteAttachments bool
	// Artifacts are the files each answer's turn returned (KIN-131), by answer message id.
	Artifacts map[string][]domain.Artifact
	// Tools are the tool calls of the turn that wrote each of the newest MaxToolTurns answers (KIN-497), by answer id.
	Tools map[string]domain.ToolCalls
}

// RunningAttempt names a running attempt and its AI CLI.
type RunningAttempt struct {
	StepID string
	Fence  int64
	Agent  string
}

// PlanDiscussion returns the task's plan discussion to anyone who sees the task (domain.ErrNotFound otherwise).
func (s *Service) PlanDiscussion(ctx context.Context, p auth.Principal, taskID string) (DiscussionThread, error) {
	return s.PlanDiscussionPage(ctx, p, taskID, "")
}

// PlanDiscussionPage is PlanDiscussion; with before, a message of the task's discussion, its messages are those before that
// one (domain.ErrNotFound: no such message).
func (s *Service) PlanDiscussionPage(ctx context.Context, p auth.Principal, taskID, before string) (DiscussionThread, error) {
	return s.discussionPage(ctx, p, taskID, before, true)
}

// ReadPlanDiscussion is PlanDiscussion for a program reading on the person's behalf: the person is not on the page, so
// the answer they wait for is still sent to Telegram (KIN-644).
func (s *Service) ReadPlanDiscussion(ctx context.Context, p auth.Principal, taskID string) (DiscussionThread, error) {
	return s.discussionPage(ctx, p, taskID, "", false)
}

func (s *Service) discussionPage(ctx context.Context, p auth.Principal, taskID, before string, onPage bool) (DiscussionThread, error) {
	if err := s.discussionOn(); err != nil {
		return DiscussionThread{}, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return DiscussionThread{}, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return DiscussionThread{}, err
	}
	role, ok := v[t.ProjectID]
	if !ok {
		return DiscussionThread{}, domain.ErrNotFound
	}
	if onPage {
		s.Viewers.Seen(p.UserID, t.ID, s.now()) // KIN-144: on the page, so an answer needs no Telegram message
	}
	var out DiscussionThread
	if before != "" {
		if m, err := s.Discussion.Message(ctx, before); err != nil {
			return out, err
		} else if m.TaskID != t.ID {
			return out, domain.ErrNotFound
		}
	}
	if out.Messages, err = s.Discussion.Messages(ctx, t.ID, before, MaxDiscussionList+1); err != nil {
		return out, err
	}
	out.Messages, out.Earlier = newest(out.Messages, MaxDiscussionList)
	if out.Limits, err = s.Discussion.DiscussionLimits(ctx); err != nil {
		return out, err
	}
	if out.Used, err = s.Discussion.CountUserMessages(ctx, t.ID); err != nil {
		return out, err
	}
	prev, inFlight, err := s.turnInFlight(ctx, t.ID)
	if err != nil {
		return out, err
	}
	out.InFlight, out.Session = inFlight, prev.Session != ""
	if prev.State == domain.PlanningRunning {
		out.Running = &RunningAttempt{StepID: prev.StepID(), Fence: prev.Fence, Agent: prev.Agent}
	}
	why, err := s.workRefusal(ctx, p, role, t)
	if err != nil {
		return out, err
	}
	out.CanWrite = why == "" && discussable(t) == nil
	if s.attachmentsOn() == nil {
		if out.Attachments, err = s.Attachments.MessageAttachments(ctx, t.ID); err != nil {
			return out, err
		}
		if out.Drafts, err = s.Attachments.DraftAttachments(ctx, t.ID, p.UserID); err != nil {
			return out, err
		}
		out.AttachmentLimits = s.attachmentLimits()
		out.CanDeleteAttachments = p.Owner || role == RoleOwner || role == RoleProjectAdmin
	}
	if out.Artifacts, err = s.answerArtifacts(ctx, t.ID, out.Messages); err != nil {
		return out, err
	}
	if out.Tools, err = s.answerTools(ctx, out.Messages); err != nil {
		return out, err
	}
	return out, nil
}

// answerTools are the tool calls of the turns that wrote the newest MaxToolTurns answers (KIN-497), by answer id.
func (s *Service) answerTools(ctx context.Context, msgs []domain.DiscussionMessage) (map[string]domain.ToolCalls, error) {
	if s.Tools == nil || s.Planning == nil {
		return nil, nil
	}
	out := map[string]domain.ToolCalls{}
	seen := 0
	for i := len(msgs) - 1; i >= 0 && seen < MaxToolTurns; i-- {
		m := msgs[i]
		if m.Role != domain.RoleAssistant || m.RunID == "" {
			continue
		}
		seen++
		run, err := s.Planning.PlanningRun(ctx, m.RunID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c, err := s.toolCalls(ctx, run.StepID(), run.Fence, false)
		if err != nil {
			return nil, err
		}
		if c != nil {
			out[m.ID] = *c
		}
	}
	return out, nil
}

// DiscussionLimits returns the discussion limits.
func (s *Service) DiscussionLimits(ctx context.Context) (domain.DiscussionLimits, error) {
	if err := s.discussionOn(); err != nil {
		return domain.DiscussionLimits{}, err
	}
	return s.Discussion.DiscussionLimits(ctx)
}

// SetDiscussionLimits changes the discussion limits (the Owner only; audited).
func (s *Service) SetDiscussionLimits(ctx context.Context, p auth.Principal, l domain.DiscussionLimits) (domain.DiscussionLimits, error) {
	if err := s.discussionOn(); err != nil {
		return l, err
	}
	if !p.Owner {
		return l, ErrForbidden
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		// A client that does not know the chat's cap (KIN-417), queue timeout (KIN-419) or the reports' cap (KIN-701) keeps them.
		if l.ChatAnswerTimeout == 0 || l.ChatAnswerTokens == 0 || l.ChatQueueTimeout == 0 || l.ReportTimeout == 0 || l.ReportTokens == 0 {
			cur, err := s.Discussion.DiscussionLimits(ctx)
			if err != nil {
				return err
			}
			if l.ChatAnswerTimeout == 0 {
				l.ChatAnswerTimeout = cur.ChatAnswerTimeout
			}
			if l.ChatAnswerTokens == 0 {
				l.ChatAnswerTokens = cur.ChatAnswerTokens
			}
			if l.ChatQueueTimeout == 0 {
				l.ChatQueueTimeout = cur.ChatQueueTimeout
			}
			if l.ReportTimeout == 0 {
				l.ReportTimeout = cur.ReportTimeout
			}
			if l.ReportTokens == 0 {
				l.ReportTokens = cur.ReportTokens
			}
		}
		if err := l.Validate(); err != nil {
			return err
		}
		if err := s.Discussion.SetDiscussionLimits(ctx, l, p.UserID, s.now()); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDiscussionLimitsChanged,
			Subject: "settings:plan_discussion", Details: map[string]string{
				"maxMessageChars": strconv.Itoa(l.MaxMessageChars), "maxMessagesPerPlan": strconv.Itoa(l.MaxMessagesPerPlan),
				"maxMessagesPerHour": strconv.Itoa(l.MaxMessagesPerHour), "answerTimeout": l.AnswerTimeout.String(),
				"chatAnswerTimeout": l.ChatAnswerTimeout.String(), "chatAnswerTokens": strconv.Itoa(l.ChatAnswerTokens),
				"chatQueueTimeout": l.ChatQueueTimeout.String(), "reportTimeout": l.ReportTimeout.String(),
				"reportTokens": strconv.Itoa(l.ReportTokens)}})
	})
	return l, err
}

// scheduleDiscussionRun is the scheduler's pass over a chat turn (in the caller's transaction): a turn without an
// answer after the limit's timeout FAILS (its CLI is stopped), an expired lease FAILS it, a due turn is routed to
// a runner and assigned. A turn that cannot be placed waits (PENDING) until the timeout; the task is not blocked.
func (s *Service) scheduleDiscussionRun(ctx context.Context, run *domain.PlanningRun, now time.Time) error {
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return err
	}
	running, runner, fence := run.State == domain.PlanningRunning, run.RunnerID, run.Fence
	switch {
	case now.Sub(run.CreatedAt) >= lim.AnswerTimeout:
		why := "no answer within " + lim.AnswerTimeout.String()
		if run.WaitDetail != "" {
			why += " (" + run.WaitDetail + ")"
		}
		if err := s.failTurn(ctx, run, why+"; send it again", now); err != nil {
			return err
		}
		if running && s.Dispatcher != nil {
			return s.Dispatcher.Cancel(ctx, runner, run.StepID(), fence, CancelReasonCancelled)
		}
		return nil
	case run.LeaseExpired(now):
		if err := s.failTurn(ctx, run, "lease expired: the runner stopped reporting on the answer; send it again", now); err != nil {
			return err
		}
		if s.Dispatcher == nil {
			return nil
		}
		return s.Dispatcher.Cancel(ctx, runner, run.StepID(), fence, CancelReasonStale)
	case !run.Due(now):
		return nil
	}
	t, err := s.Repo.Task(ctx, run.TaskID)
	if err != nil {
		return err
	}
	if discussable(t) != nil {
		return s.failTurn(ctx, run, "the task's plan can no longer change ("+string(t.State)+")", now)
	}
	c, choice, reason, ok, err := s.routeDiscussion(ctx, t, *run)
	if err != nil {
		return err
	}
	if !ok {
		if run.Wait(reason.Code, reason.Detail, now) {
			return s.Planning.SavePlanningRun(ctx, run)
		}
		return nil
	}
	repos, err := s.repositories(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	if len(repos) == 0 {
		return s.failTurn(ctx, run, "the project has no repository", now)
	}
	start := run.StartIn(repos, t.Repository)
	in, err := s.discussionInput(ctx, t, *run, repos)
	if err != nil {
		return err
	}
	in.Start = start
	fence, resume, err := run.Assign(c.ID, choice, now, s.leaseTTL())
	if err != nil {
		return err
	}
	if err := s.Planning.SavePlanningRun(ctx, run); err != nil {
		return err
	}
	in.Resumed = resume != ""
	files, err := s.MessageAttachments(ctx, run.MessageID)
	if err != nil {
		return err
	}
	in.Attachments = len(files)
	reads, err := s.plannerReads(ctx, t.ProjectID, c, repos, start)
	if err != nil {
		return err
	}
	in.Reads = len(reads) > 0
	return s.Dispatcher.Assign(ctx, c.ID, Assignment{StepID: run.StepID(), StepKey: plannerStepKey, Fence: fence,
		ExecutionID: run.StepID(), TaskID: t.ID, ProjectID: t.ProjectID, Repository: start, Agent: choice.Agent,
		Model: choice.Model, Role: RolePlanner, Prompt: domain.DiscussionPrompt(in), Resume: resume, Attachments: files, Reads: reads})
}

// discussionInput gathers a turn's prompt: the current revision, the planner's context package, the history before
// the message and the message.
func (s *Service) discussionInput(ctx context.Context, t domain.Task, run domain.PlanningRun, repos []domain.RepositoryInfo) (domain.DiscussionInput, error) {
	rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
	if err != nil {
		return domain.DiscussionInput{}, err
	}
	m, err := s.Discussion.Message(ctx, run.MessageID)
	if err != nil {
		return domain.DiscussionInput{}, err
	}
	in := domain.DiscussionInput{Task: t, Repositories: repos, Revision: rev.Number(), Risk: rev.Risk(), Plan: rev.Plan(),
		Message: m.Text}
	if pr, err := s.Planning.LatestPlanRun(ctx, t.ID); err == nil {
		in.Context = pr.Context
	} else if !errors.Is(err, domain.ErrNotFound) {
		return in, err
	}
	hist, err := s.Discussion.Messages(ctx, t.ID, "", domain.MaxDiscussionHistory+1)
	if err != nil {
		return in, err
	}
	for _, h := range hist {
		if h.ID != m.ID && h.ReplyTo != m.ID {
			in.History = append(in.History, h)
		}
	}
	return in, nil
}

// routeDiscussion prefers the runner and CLI holding the planner's session (it is resumed there); otherwise the
// planner role is routed like the planner (a fresh session).
func (s *Service) routeDiscussion(ctx context.Context, t domain.Task, run domain.PlanningRun) (Candidate, domain.AgentChoice, domain.Reason, bool, error) {
	if run.Session != "" && s.Agents != nil {
		r, err := s.Agents.Route(ctx, t.ProjectID, RolePlanner, "")
		if err != nil {
			return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, fmt.Errorf("routing the planner: %w", err)
		}
		i := slices.IndexFunc(r.Chain, func(c domain.AgentChoice) bool { return c.Agent == run.SessionAgent })
		cooling := false
		if r.Cooling != nil {
			_, cooling = r.Cooling(run.SessionRunner, run.SessionAgent)
		}
		if i >= 0 && !cooling {
			cands, err := s.Runners.Candidates(ctx, t.ProjectID)
			if err != nil {
				return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, fmt.Errorf("runner candidates: %w", err)
			}
			for _, c := range cands {
				if c.ID == run.SessionRunner && c.EligibleForCLI(run.SessionAgent, nil) {
					return c, r.Chain[i], domain.Reason{}, true, nil
				}
			}
		}
	}
	return s.routePlanner(ctx, t.ProjectID, t.Agent)
}

// failTurn ends a chat turn without an answer: the run and its message FAIL with why (the message may be sent again).
func (s *Service) failTurn(ctx context.Context, run *domain.PlanningRun, why string, now time.Time) error {
	if err := run.Fail(why, now); err != nil {
		return err
	}
	if err := s.Planning.SavePlanningRun(ctx, run); err != nil {
		return err
	}
	return s.failMessage(ctx, run, run.Reason, now)
}

func (s *Service) failMessage(ctx context.Context, run *domain.PlanningRun, why string, now time.Time) error {
	m, err := s.Discussion.Message(ctx, run.MessageID)
	if err != nil {
		return err
	}
	if m.RunID != run.ID || m.Fail(why, now) != nil {
		return nil // the message moved on (answered, sent again)
	}
	return s.Discussion.SaveMessage(ctx, &m)
}

// deliverTurn records that the turn's CLI started on the message.
func (s *Service) deliverTurn(ctx context.Context, run *domain.PlanningRun, now time.Time) error {
	m, err := s.Discussion.Message(ctx, run.MessageID)
	if err != nil {
		return err
	}
	if m.RunID != run.ID || m.Status != domain.MessagePending {
		return nil
	}
	if err := m.Deliver(now); err != nil {
		return err
	}
	return s.Discussion.SaveMessage(ctx, &m)
}

// completeDiscussion stores the turn's answer (in the attempt's transaction): the assistant message with its usage
// and CLI time; a proposed plan becomes the next revision through SubmitPlan when it was written for the current
// revision; a system notice says what became of it. Nothing in the answer changes scope or rights beyond what the
// plan validation and the Policy Evaluator accept.
func (s *Service) completeDiscussion(ctx context.Context, run *domain.PlanningRun, now time.Time) error {
	m, err := s.Discussion.Message(ctx, run.MessageID)
	if err != nil {
		return err
	}
	if m.RunID == run.ID && m.Status == domain.MessagePending {
		// execution.started was lost (the fence proves the attempt is current): the answer delivers the message.
		if err := m.Deliver(now); err != nil {
			return err
		}
	}
	if m.RunID != run.ID || m.Status != domain.MessageDelivered {
		if err := run.Cancel("the message no longer waits for this answer", now); err != nil {
			return err
		}
		return s.Planning.SavePlanningRun(ctx, run)
	}
	text := strings.TrimSpace(run.Result)
	if text == "" {
		return s.failTurn(ctx, run, "the AI gave no answer; send it again", now)
	}
	t, err := s.Repo.Task(ctx, run.TaskID)
	if err != nil {
		return err
	}
	var work time.Duration
	if m.DeliveredAt != nil {
		work = now.Sub(*m.DeliveredAt)
	}
	// KIN-518: options the answer offers become a decision card; the block itself is not repeated in the answer.
	offer, offered, oerr := domain.DiscussionOptions(text)
	if offered && oerr == nil && s.Decisions == nil {
		oerr = errors.New("decision requests are not configured") // the block stays in the answer: nothing else shows the options
	}
	shown := text
	if offered && oerr == nil {
		shown = domain.WithoutOptionsBlock(text)
	}
	ans := domain.NewAnswer(s.NewID(), m, t.PlanRevision, run.Agent, run.Model, shown, run.Usage, work, run.ID, now)
	if err := s.Discussion.CreateMessage(ctx, &ans); err != nil {
		return err
	}
	created := 0
	if plan, proposed, perr := domain.ProposedPlan(text); proposed {
		notice, wording := s.applyProposedPlan(ctx, t, m, run, plan, perr)
		if notice == "" {
			return wording.err
		}
		if notice == domain.NoticeRevisionCreated {
			created = wording.revision
		}
		n := domain.NewNotice(s.NewID(), m, t.PlanRevision, notice, wording.text, created, now)
		if err := s.Discussion.CreateMessage(ctx, &n); err != nil {
			return err
		}
	}
	if offered {
		if oerr != nil {
			n := domain.NewNotice(s.NewID(), m, t.PlanRevision, domain.NoticeOptionsRejected,
				"the offered options were not accepted: "+oerr.Error(), 0, now)
			if err := s.Discussion.CreateMessage(ctx, &n); err != nil {
				return err
			}
		} else if err := s.planningDecisionAsked(ctx, t, run, offer, now); err != nil {
			return err
		}
	}
	if err := m.Answer(now); err != nil {
		return err
	}
	if err := s.Discussion.SaveMessage(ctx, &m); err != nil {
		return err
	}
	if err := run.Succeed(created, now); err != nil {
		return err
	}
	if err := s.Planning.SavePlanningRun(ctx, run); err != nil {
		return err
	}
	if err := s.announceAnswer(ctx, t, ans, now); err != nil {
		return err
	}
	d := map[string]string{"message": m.ID, "answer": ans.ID, "agent": run.Agent, "workMs": strconv.FormatInt(work.Milliseconds(), 10)}
	if u := run.Usage; u != (domain.AgentUsage{}) {
		d["inputTokens"], d["outputTokens"] = strconv.FormatInt(u.InputTokens, 10), strconv.FormatInt(u.OutputTokens, 10)
		d["costUsd"] = strconv.FormatFloat(u.CostUSD, 'f', 4, 64)
	}
	if created > 0 {
		d["revision"] = strconv.Itoa(created)
	}
	return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDiscussionAnswered, ProjectID: t.ProjectID,
		Subject: "task:" + t.ID, Details: d})
}

type planOutcome struct {
	text     string
	revision int
	err      error
}

// applyProposedPlan tries the answer's plan: the notice code and its wording, or "" with an error to return.
func (s *Service) applyProposedPlan(ctx context.Context, t domain.Task, m domain.DiscussionMessage, run *domain.PlanningRun,
	plan domain.Plan, perr error) (string, planOutcome) {
	if perr != nil {
		return domain.NoticePlanRejected, planOutcome{text: "the proposed plan was not accepted: " + perr.Error()}
	}
	if m.PlanRevision != t.PlanRevision {
		return domain.NoticePlanOutdated, planOutcome{text: fmt.Sprintf(
			"the proposed plan was written for revision %d, but revision %d is current; it was not applied", m.PlanRevision, t.PlanRevision)}
	}
	if t.State == domain.TaskRunning { // KIN-534: no approval; the revision may not widen what the plan allows
		rev, err := s.ReviseRunningPlan(ctx, t.ID, plan, PlannerAuthorPrefix+run.Agent, m.ID, 0)
		var ve *domain.ValidationError
		switch {
		case errors.As(err, &ve):
			return domain.NoticePlanRejected, planOutcome{text: "the proposed plan was not accepted: " + err.Error()}
		case err != nil:
			return "", planOutcome{err: err}
		}
		return domain.NoticeRevisionCreated, planOutcome{revision: rev.Number(), text: fmt.Sprintf(
			"revision %d was created from the answer (risk %s); it applies to the steps that have not started, without an approval", rev.Number(), rev.Risk())}
	}
	if t.CanAcceptPlan() != nil {
		return domain.NoticePlanNotApplied, planOutcome{text: "the task's state no longer takes a new plan; it was not applied"}
	}
	// SubmitPlan joins this transaction without a savepoint: only its validation (before any write) becomes a
	// notice; any other error rolls the whole completion back.
	rev, err := s.SubmitPlan(ctx, t.ID, plan, PlannerAuthorPrefix+run.Agent)
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		return domain.NoticePlanRejected, planOutcome{text: "the proposed plan was not accepted: " + err.Error()}
	case err != nil:
		return "", planOutcome{err: err}
	}
	if err := s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDiscussionRevisionCreated,
		ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"message": m.ID,
			"revision": strconv.Itoa(rev.Number()), "risk": string(rev.Risk()), "planHash": rev.Hash(), "author": rev.CreatedBy()}}); err != nil {
		return "", planOutcome{err: err}
	}
	return domain.NoticeRevisionCreated, planOutcome{revision: rev.Number(), text: fmt.Sprintf(
		"revision %d was created from the answer (risk %s)", rev.Number(), rev.Risk())}
}

// maxAnswerRecipients bounds the participants one answer is announced to (the Alert Center's limit).
const maxAnswerRecipients = 100

// announceAnswer tells the discussion's participants (the authors of its user messages) who are not on its page
// that the AI answered (KIN-144).
func (s *Service) announceAnswer(ctx context.Context, t domain.Task, ans domain.DiscussionMessage, now time.Time) error {
	if s.Notifier == nil {
		return nil
	}
	ms, err := s.Discussion.Messages(ctx, t.ID, "", MaxDiscussionList)
	if err != nil {
		return err
	}
	var away []string
	for _, m := range ms {
		if m.Role == domain.RoleUser && m.Author != "" && !slices.Contains(away, m.Author) && !s.Viewers.Present(m.Author, t.ID, now) &&
			len(away) < maxAnswerRecipients {
			away = append(away, m.Author)
		}
	}
	if len(away) == 0 {
		return nil
	}
	return s.notify(ctx, t, TaskEvent{Kind: EventPlanAnswer, Seq: ans.ID, Participants: away})
}
