package app

import (
	"context"
	"errors"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The one talk about a task (KIN-435, domain/talk.go). It has no store of its own: a message is a question of the task
// chat, a note to the agent or a message of the plan discussion, and stays under that one's rights, limits, cleaning and
// audit. Here only what the next message is gets decided, in the transaction that stores it.

// ErrTalkFiles: only a message about the plan carries files.
var ErrTalkFiles = errors.New("workflow: only a message about the plan carries files")

// ErrRequestKeyUsed: the request key already stored these words as a message of another kind.
var ErrRequestKeyUsed = errors.New("workflow: the request key stored a message of another kind")

// TalkBudget is how much of a limit is used.
type TalkBudget struct{ Used, Max int }

// Talk says what p's next message about a task does, and the limits it stands under.
type Talk struct {
	Kind            domain.TalkKind
	Because         domain.TalkReason
	MaxMessageChars int
	Messages        TalkBudget    // of the plan discussion (kind plan) or the notes (kind note); zero for a question
	Hour            TalkBudget    // p's messages of every kind and task in the last hour
	RetryAfter      time.Duration // the hour is used up: when the next message is taken
}

// TaskTalk is what p's next message about the task does now, to anyone who sees the task (domain.ErrNotFound otherwise).
func (s *Service) TaskTalk(ctx context.Context, p auth.Principal, taskID string) (Talk, error) {
	if err := s.taskChatOn(); err != nil {
		return Talk{}, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return Talk{}, err
	}
	out, err := s.nextTalk(ctx, p, t)
	if err != nil {
		return Talk{}, err
	}
	now := s.now()
	recent, err := s.hourlySends(ctx, p.UserID, now.Add(-time.Hour))
	if err != nil {
		return Talk{}, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return Talk{}, err
	}
	out.Hour = TalkBudget{Used: len(recent), Max: lim.MaxMessagesPerHour}
	lim.MaxMessagesPerPlan = 1
	var le *domain.LimitError
	if errors.As(lim.Check(false, 0, recent, now), &le) {
		out.RetryAfter = le.RetryAfter
	}
	return out, nil
}

// nextTalk is the kind of p's next message with its own limits (the hour is TaskTalk's).
func (s *Service) nextTalk(ctx context.Context, p auth.Principal, t domain.Task) (Talk, error) {
	stand := domain.TalkStand{Task: t}
	switch err := s.mayAsk(ctx, p, t); {
	case err == nil:
		stand.MayAsk = true
	case !errors.Is(err, ErrForbidden): // not even a reader
		return Talk{}, err
	}
	switch err := s.mayWork(ctx, p, t); {
	case err == nil:
		stand.MayWork = true
	case !errors.Is(err, ErrForbidden):
		return Talk{}, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return Talk{}, err
	}
	var plan, notes TalkBudget
	if s.discussionOn() == nil {
		plan.Max = lim.MaxMessagesPerPlan
		if plan.Used, err = s.Discussion.CountUserMessages(ctx, t.ID); err != nil {
			return Talk{}, err
		}
	}
	if s.agentNotesOn() == nil {
		notes.Max = MaxAgentNotes
		had, err := s.AgentNotes.AgentNotes(ctx, t.ID, MaxAgentNotes)
		if err != nil {
			return Talk{}, err
		}
		notes.Used = len(had)
	}
	if r, ok := s.Integrate.(MergeReviewReader); ok && t.State == domain.TaskVerifying {
		if _, stand.MergeWaits, err = r.PendingMerge(ctx, t.ID); err != nil {
			return Talk{}, err
		}
	}
	stand.PlanLeft, stand.NotesLeft = plan.Max-plan.Used, notes.Max-notes.Used
	out := Talk{MaxMessageChars: lim.MaxMessageChars}
	out.Kind, out.Because = domain.NextTalk(stand)
	if out.Because == domain.TalkPlanLimit && plan.Max == 0 || out.Because == domain.TalkNoteLimit && notes.Max == 0 {
		out.Because = "" // not on in this process: no limit was reached
	}
	switch out.Kind {
	case domain.TalkPlan:
		out.Messages = plan
	case domain.TalkNote:
		out.Messages = notes
		out.MaxMessageChars = min(out.MaxMessageChars, domain.MaxAgentNoteChars)
	}
	return out, nil
}

// TalkSaid is a stored message: the one its Kind names is set.
type TalkSaid struct {
	Kind     domain.TalkKind
	Question TaskChatPosted
	Note     domain.AgentNote
	Message  domain.DiscussionMessage
	Replayed bool // the same request key brought the message sent before, whatever kind it was
}

// SayInTalk stores p's message as the kind the person was shown (as). If a message would be another kind by now, nothing
// is stored: a *domain.TalkMoved says which. The request key counts over all kinds: a message whose answer was lost is
// given back, never stored a second time as something else.
func (s *Service) SayInTalk(ctx context.Context, p auth.Principal, taskID string, as domain.TalkKind, text, requestKey string,
	attachments ...string) (TalkSaid, error) {
	if err := s.taskChatOn(); err != nil {
		return TalkSaid{}, err
	}
	if err := validRequestKey(requestKey); err != nil {
		return TalkSaid{}, err
	}
	var out TalkSaid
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
		before, err := s.saidBefore(ctx, p, t, requestKey)
		if err != nil {
			return err
		}
		if before != domain.TalkNone {
			as = before
		} else {
			now, err := s.nextTalk(ctx, p, t)
			if err != nil {
				return err
			}
			if now.Kind != as {
				return &domain.TalkMoved{Now: now.Kind, Because: now.Because}
			}
			if as != domain.TalkPlan && len(attachments) > 0 {
				return ErrTalkFiles
			}
		}
		out.Kind = as
		switch as {
		case domain.TalkPlan:
			out.Message, out.Replayed, refused, err = s.storeMessage(ctx, p, t, text, requestKey, false, attachments)
		case domain.TalkNote:
			out.Note, out.Replayed, refused, err = s.storeAgentNote(ctx, p, t, text, requestKey)
		default:
			out.Question, refused, err = s.storeQuestion(ctx, p, t, text, requestKey)
			out.Replayed = out.Question.Replayed
		}
		return err
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return TalkSaid{}, err
	}
	if out.Kind == domain.TalkQuestion {
		out.Question, err = s.withWait(ctx, p, projectID, out.Question)
	}
	return out, err
}

// keyIsFree refuses a new message of kind whose request key stored one of another kind while the key counts (each kind
// has looked among its own before): the former endpoints take the keys of the same drafts.
func (s *Service) keyIsFree(ctx context.Context, p auth.Principal, t domain.Task, key string, kind domain.TalkKind) error {
	switch before, err := s.saidBefore(ctx, p, t, key); {
	case err != nil:
		return err
	case before != domain.TalkNone && before != kind:
		return ErrRequestKeyUsed
	}
	return nil
}

// saidBefore names the kind of the message that p's request key stored on the task, while the key counts.
func (s *Service) saidBefore(ctx context.Context, p auth.Principal, t domain.Task, key string) (domain.TalkKind, error) {
	if key == "" {
		return domain.TalkNone, nil
	}
	now := s.now()
	stores := []struct {
		kind domain.TalkKind
		on   bool
		at   func() (time.Time, error)
	}{
		{domain.TalkQuestion, s.Chats != nil, func() (time.Time, error) {
			m, err := s.Chats.ChatQuestionByRequestKey(ctx, t.ID, p.UserID, key)
			return m.CreatedAt, err
		}},
		{domain.TalkPlan, s.discussionOn() == nil, func() (time.Time, error) {
			m, err := s.Discussion.MessageByRequestKey(ctx, t.ID, p.UserID, key)
			return m.CreatedAt, err
		}},
		{domain.TalkNote, s.agentNotesOn() == nil, func() (time.Time, error) {
			n, err := s.AgentNotes.AgentNoteByRequestKey(ctx, t.ID, p.UserID, key)
			return n.CreatedAt, err
		}},
	}
	for _, st := range stores {
		if !st.on {
			continue
		}
		at, err := st.at()
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return domain.TalkNone, err
		case requestkey.Live(at, now):
			return st.kind, nil
		}
	}
	return domain.TalkNone, nil
}
