package app

import (
	"context"
	"errors"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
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
	// AgentNoteByRequestKey finds the author's note on the task that came with key (KIN-430); domain.ErrNotFound.
	AgentNoteByRequestKey(ctx context.Context, taskID, author, key string) (domain.AgentNote, error)
	// ForgetAgentNoteRequestKey lets go of a note's request key (past its window).
	ForgetAgentNoteRequestKey(ctx context.Context, id string) error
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

// ErrAgentNotesUnavailable: messages to the agent are not configured in this process.
var ErrAgentNotesUnavailable = errors.New("workflow: messages to the agent not configured")

func (s *Service) agentNotesOn() error {
	if s.AgentNotes == nil || s.Discussion == nil {
		return ErrAgentNotesUnavailable
	}
	return nil
}

// PostAgentNote stores a message to the agent of a working task by someone who may work on it. No answer starts: the
// next work attempt of the task reads it. The chat's message length and hourly limit apply.
func (s *Service) PostAgentNote(ctx context.Context, p auth.Principal, taskID, text string) (domain.AgentNote, error) {
	n, _, err := s.PostAgentNoteKeyed(ctx, p, taskID, text, "")
	return n, err
}

// PostAgentNoteKeyed is PostAgentNote with the request key of the draft (KIN-430; "": none): while the key counts, a
// retry of the same submission gets the note the first try stored (replayed) instead of a second one.
func (s *Service) PostAgentNoteKeyed(ctx context.Context, p auth.Principal, taskID, text, requestKey string) (domain.AgentNote, bool, error) {
	if err := s.agentNotesOn(); err != nil {
		return domain.AgentNote{}, false, err
	}
	if err := validRequestKey(requestKey); err != nil {
		return domain.AgentNote{}, false, err
	}
	replayed := false
	var out domain.AgentNote
	var refused error
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		out, replayed, refused, err = s.storeAgentNote(ctx, p, t, text, requestKey)
		return err
	})
	if err == nil && refused != nil {
		return domain.AgentNote{}, false, refused
	}
	return out, replayed, err
}

// storeAgentNote stores the note in the caller's transaction (see PostAgentNoteKeyed): who may work on the task, the
// chat's length and hourly limits, the draft's request key, the audit entry. A refusal by a limit comes back as
// refused (the limit hit is recorded, so the caller commits and then reports it); every other refusal as err.
func (s *Service) storeAgentNote(ctx context.Context, p auth.Principal, t domain.Task, text, requestKey string) (
	out domain.AgentNote, replayed bool, refused, err error) {
	if err := s.mayWork(ctx, p, t); err != nil {
		return out, false, nil, err
	}
	lim, err := s.Discussion.DiscussionLimits(ctx)
	if err != nil {
		return out, false, nil, err
	}
	now := s.now()
	if requestKey != "" {
		before, err := s.AgentNotes.AgentNoteByRequestKey(ctx, t.ID, p.UserID, requestKey)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return out, false, nil, err
		case requestkey.Live(before.CreatedAt, now):
			return before, true, nil, nil
		default:
			if err := s.AgentNotes.ForgetAgentNoteRequestKey(ctx, before.ID); err != nil {
				return out, false, nil, err
			}
		}
	}
	if err := s.keyIsFree(ctx, p, t, requestKey, domain.TalkNote); err != nil {
		return out, false, nil, err
	}
	n, err := domain.NewAgentNote(s.NewID(), t, p.UserID, text, lim, now)
	n.RequestKey = requestKey
	var le *domain.LimitError
	if errors.As(err, &le) {
		return out, false, le, s.limitHit(ctx, p, t, le)
	}
	if err != nil {
		return out, false, nil, err
	}
	// One hourly budget with the plan chat and the task chat; at most MaxAgentNotes a task, which an agent can still
	// be given.
	recent, err := s.hourlySends(ctx, p.UserID, now.Add(-time.Hour))
	if err != nil {
		return out, false, nil, err
	}
	had, err := s.AgentNotes.AgentNotes(ctx, t.ID, MaxAgentNotes)
	if err != nil {
		return out, false, nil, err
	}
	perTask := lim
	perTask.MaxMessagesPerPlan = MaxAgentNotes
	if err := perTask.Check(false, len(had), recent, now); errors.As(err, &le) {
		return out, false, le, s.limitHit(ctx, p, t, le)
	}
	if err := s.AgentNotes.CreateAgentNote(ctx, n); err != nil {
		return out, false, nil, err
	}
	return n, false, nil, s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindAgentNoteSent, ProjectID: t.ProjectID,
		Subject: "task:" + t.ID, Details: map[string]string{"note": n.ID}})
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
	out.Limits.MaxMessageChars = min(out.Limits.MaxMessageChars, domain.MaxAgentNoteChars) // what a note may hold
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

// notesCarried records that the work assignment of step under fence carried the notes its prompt holds whole (KIN-398):
// the first such assignment, or the next one when that one's claim lapsed before an attempt. A reviewer's or a
// publisher's prompt carries none.
func (s *Service) notesCarried(ctx context.Context, e *domain.Execution, st *domain.Step, notes []domain.AgentNote, fence int64, now time.Time) error {
	if s.AgentNotes == nil || len(notes) == 0 || st.Review && (st.Phase == domain.PhaseReview || st.Phase == domain.PhasePublish) {
		return nil
	}
	var ids []string
	for _, n := range domain.NotesCarried(notes) {
		if e.NoteToMark(n, st.ID, fence) {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return s.AgentNotes.MarkAgentNotesRead(ctx, ids, st.ID, fence, now)
}
