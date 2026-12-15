package app

import (
	"context"
	"errors"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AgentNoteRepository stores the person's messages to the agent while a task works (KIN-398), in the caller's transaction.
type AgentNoteRepository interface {
	CreateAgentNote(ctx context.Context, n domain.AgentNote) error
	// AgentNotes returns the task's newest limit notes, oldest first.
	AgentNotes(ctx context.Context, taskID string, limit int) ([]domain.AgentNote, error)
	// AgentNoteTimes returns when the author wrote notes since `since` (all tasks): the hourly limit.
	AgentNoteTimes(ctx context.Context, author string, since time.Time) ([]time.Time, error)
	// MarkAgentNotesRead records the assignment that carried the notes, for those no assignment carried before.
	MarkAgentNotesRead(ctx context.Context, ids []string, stepID string, fence int64, at time.Time) error
}

// KindAgentNoteSent is the audit kind of a note to the agent.
const KindAgentNoteSent = "task.agent_note_sent"

// MaxAgentNotes bounds the notes one task lists and an agent is given.
const MaxAgentNotes = 50

// AgentNoteView is a note with when an agent read it.
type AgentNoteView struct {
	Note domain.AgentNote
	Read *domain.NoteRead // nil: the next work attempt reads it
}

// AgentNotesOf is a task's notes for anyone who sees the task, and whether p may write one now.
type AgentNotesOf struct {
	Notes    []AgentNoteView
	CanWrite bool
	Limits   domain.DiscussionLimits
}

func (s *Service) agentNotesOn() error {
	if s.AgentNotes == nil || s.Discussion == nil {
		return ErrDiscussionUnavailable
	}
	return nil
}

// PostAgentNote stores a message to the agent of a working task by someone who may work on it. No answer starts: the
// next work attempt of the task reads it. The chat's message length and hourly limit apply.
func (s *Service) PostAgentNote(ctx context.Context, p auth.Principal, taskID, text string) (domain.AgentNote, error) {
	if err := s.agentNotesOn(); err != nil {
		return domain.AgentNote{}, err
	}
	var out domain.AgentNote
	var refused error
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		if err := s.mayWork(ctx, p, t); err != nil {
			return err
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		now := s.now()
		n, err := domain.NewAgentNote(s.NewID(), t, p.UserID, text, lim, now)
		var le *domain.LimitError
		if errors.As(err, &le) {
			refused = le
			return s.limitHit(ctx, p, t, le)
		}
		if err != nil {
			return err
		}
		recent, err := s.AgentNotes.AgentNoteTimes(ctx, p.UserID, now.Add(-time.Hour))
		if err != nil {
			return err
		}
		if err := lim.Check(false, 0, recent, now); errors.As(err, &le) {
			refused = le
			return s.limitHit(ctx, p, t, le)
		}
		if err := s.AgentNotes.CreateAgentNote(ctx, n); err != nil {
			return err
		}
		out = n
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindAgentNoteSent, ProjectID: t.ProjectID,
			Subject: "task:" + t.ID, Details: map[string]string{"note": n.ID}})
	})
	if err == nil && refused != nil {
		return domain.AgentNote{}, refused
	}
	return out, err
}

// TaskAgentNotes returns the task's notes with who read them to anyone who sees the task (domain.ErrNotFound otherwise).
func (s *Service) TaskAgentNotes(ctx context.Context, p auth.Principal, taskID string) (AgentNotesOf, error) {
	if err := s.agentNotesOn(); err != nil {
		return AgentNotesOf{}, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return AgentNotesOf{}, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return AgentNotesOf{}, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return AgentNotesOf{}, domain.ErrNotFound
	}
	notes, err := s.AgentNotes.AgentNotes(ctx, t.ID, MaxAgentNotes)
	if err != nil {
		return AgentNotesOf{}, err
	}
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return AgentNotesOf{}, err
	}
	out := AgentNotesOf{Notes: make([]AgentNoteView, 0, len(notes))}
	for _, n := range notes {
		view := AgentNoteView{Note: n}
		if r, ok := e.NoteReadBy(n); ok {
			view.Read = &r
		}
		out.Notes = append(out.Notes, view)
	}
	if out.Limits, err = s.Discussion.DiscussionLimits(ctx); err != nil {
		return out, err
	}
	out.CanWrite = domain.TakesAgentNotes(t) && s.mayWork(ctx, p, t) == nil
	return out, nil
}

// workNotes are the notes an agent's attempt is given: the task's newest, oldest first; none when notes are off.
func (s *Service) workNotes(ctx context.Context, taskID string) ([]domain.AgentNote, error) {
	if s.AgentNotes == nil {
		return nil, nil
	}
	return s.AgentNotes.AgentNotes(ctx, taskID, MaxAgentNotes)
}

// notesCarried records that the work assignment of step under fence carried the notes (KIN-398): a reviewer's or a
// publisher's prompt carries none.
func (s *Service) notesCarried(ctx context.Context, st *domain.Step, notes []domain.AgentNote, fence int64, now time.Time) error {
	if s.AgentNotes == nil || len(notes) == 0 || st.Review && (st.Phase == domain.PhaseReview || st.Phase == domain.PhasePublish) {
		return nil
	}
	ids := make([]string, 0, len(notes))
	for _, n := range notes {
		if n.ReadAt == nil {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return s.AgentNotes.MarkAgentNotesRead(ctx, ids, st.ID, fence, now)
}
