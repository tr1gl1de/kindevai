package app

import (
	"context"
	"errors"
	"slices"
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

// TalkMode is a kind p's next message could have (KIN-422), with its own limits.
type TalkMode struct {
	Kind            domain.TalkKind
	Because         domain.TalkReason // "": it may be chosen; else why not
	MaxMessageChars int
	Messages        TalkBudget        // of the plan discussion (plan) or the notes (note, interrupt); zero for a question
	Stops           []domain.TalkStop // interrupt: the attempts it would stop now
}

// Talk says what p's next message about a task does, and the limits it stands under.
type Talk struct {
	Kind            domain.TalkKind // unless the person chooses another of Modes
	Because         domain.TalkReason
	Modes           []TalkMode
	MaxMessageChars int
	Messages        TalkBudget    // of the kind's mode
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
	var stops []domain.TalkStop
	if stand.MayWork && t.State == domain.TaskRunning && s.Dispatcher != nil {
		e, err := s.Repo.LatestExecution(ctx, t.ID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return Talk{}, err
		}
		if err == nil {
			for _, st := range e.InterruptTargets() {
				stops = append(stops, domain.TalkStop{StepID: st.ID, Title: st.Title, Fence: st.Fence})
			}
		}
	}
	stand.PlanLeft, stand.NotesLeft, stand.Stoppable = plan.Max-plan.Used, notes.Max-notes.Used, len(stops) > 0
	// Not on in this process: the kind is not there at all, no limit was reached.
	off := func(why domain.TalkReason) bool {
		return why == domain.TalkPlanLimit && plan.Max == 0 || why == domain.TalkNoteLimit && notes.Max == 0
	}
	out := Talk{MaxMessageChars: lim.MaxMessageChars}
	out.Kind, out.Because = domain.NextTalk(stand)
	if off(out.Because) {
		out.Because = ""
	}
	for _, m := range domain.TalkModes(stand) {
		if off(m.Because) {
			continue
		}
		mode := TalkMode{Kind: m.Kind, Because: m.Because, MaxMessageChars: lim.MaxMessageChars}
		if m.Because == "" {
			switch m.Kind {
			case domain.TalkPlan:
				mode.Messages = plan
			case domain.TalkNote, domain.TalkInterrupt:
				mode.Messages = notes
				mode.MaxMessageChars = min(mode.MaxMessageChars, domain.MaxAgentNoteChars)
			}
			if m.Kind == domain.TalkInterrupt {
				mode.Stops = stops
			}
		}
		if m.Kind == out.Kind {
			out.Messages, out.MaxMessageChars = mode.Messages, mode.MaxMessageChars
		}
		out.Modes = append(out.Modes, mode)
	}
	return out, nil
}

// takes reports whether p's message may be of kind now.
func (t Talk) takes(kind domain.TalkKind) bool {
	return slices.ContainsFunc(t.Modes, func(m TalkMode) bool { return m.Kind == kind && m.Because == "" })
}

// stops are the attempts an interrupt would stop now.
func (t Talk) stops() []domain.TalkStop {
	for _, m := range t.Modes {
		if m.Kind == domain.TalkInterrupt {
			return m.Stops
		}
	}
	return nil
}

// TalkSaid is a stored message: the one its Kind names is set.
type TalkSaid struct {
	Kind     domain.TalkKind
	Question TaskChatPosted
	Note     domain.AgentNote
	Message  domain.DiscussionMessage
	// Interrupted is what an interrupt did; its message is the Note. A repeat of it comes back as the note it is stored as.
	Interrupted Interrupted
	Replayed    bool // the same request key brought the message sent before, whatever kind it was
}

// SayInTalk stores p's message as the kind the person was shown or chose (as). If it cannot be that by now, nothing is
// stored: a *domain.TalkMoved says what it would be. The request key counts over all kinds: a message whose answer was lost is
// given back, never stored a second time as something else.
// An interrupt is InterruptInTalk: without what the person confirmed it is refused here.
func (s *Service) SayInTalk(ctx context.Context, p auth.Principal, taskID string, as domain.TalkKind, text, requestKey string,
	attachments ...string) (TalkSaid, error) {
	return s.sayInTalk(ctx, p, taskID, as, text, requestKey, nil, attachments)
}

// InterruptInTalk is SayInTalk for an interrupt. confirmed are the attempts the person was told it stops: when it would
// stop anything else by now, nothing is stored or stopped and a *domain.TalkMoved names what it would be.
func (s *Service) InterruptInTalk(ctx context.Context, p auth.Principal, taskID, text, requestKey string, confirmed []domain.TalkStop) (TalkSaid, error) {
	return s.sayInTalk(ctx, p, taskID, domain.TalkInterrupt, text, requestKey, confirmed, nil)
}

func (s *Service) sayInTalk(ctx context.Context, p auth.Principal, taskID string, as domain.TalkKind, text, requestKey string,
	confirmed []domain.TalkStop, attachments []string) (TalkSaid, error) {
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
			if !now.takes(as) {
				return &domain.TalkMoved{Now: now.Kind, Because: now.Because}
			}
			if as == domain.TalkInterrupt {
				if stops := now.stops(); !domain.SameStops(confirmed, stops) {
					return &domain.TalkMoved{Now: domain.TalkInterrupt, Stops: stops}
				}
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
		case domain.TalkInterrupt:
			out.Interrupted, refused, err = s.storeInterrupt(ctx, p, t, text, requestKey)
			out.Note = out.Interrupted.Note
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
