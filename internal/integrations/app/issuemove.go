package app

import (
	"context"
	"errors"
	"slices"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Moving a card changes the issue's state in YouTrack (KIN-381). The board shows the card in its new place at once and says
// that YouTrack has not answered; the outbox carries the change as the connection's user, in order with the writes of the
// issue's task. What YouTrack says decides: a move it refuses goes back with its reason.

// KindYouTrackCardMoved: a person moved a card; who, because YouTrack only knows the connection's user.
const KindYouTrackCardMoved = "integration.youtrack_card_moved"

// MoveStore keeps the moves. Every method runs on the caller's transaction.
type MoveStore interface {
	// SaveMove stores the wish in place of the issue's last one and shows the issue in its new state. A move back on top
	// of one that is on its way keeps the state YouTrack last had.
	SaveMove(ctx context.Context, m domain.IssueMove) error
	// EndMove removes the move with the key and puts the issue as YouTrack has it; i nil: only the state goes back when
	// refused is set. Nothing happens when a newer move took its place.
	EndMove(ctx context.Context, projectID, issueID, key string, i *domain.BoardIssue, refused, detail string) error
	// DismissMove removes the issue's refused move.
	DismissMove(ctx context.Context, projectID, issueID string) error
}

// Movers is the projects context's check: may the account change cards (as on the built-in board)?
type Movers interface {
	CanEditIssues(ctx context.Context, projectID, userID string) (bool, error)
}

// MoveWriter is the write-back (IssueSync).
type MoveWriter interface {
	Move(ctx context.Context, key, projectID, issueID, field, state string) error
}

// IssueMoves moves cards and hears what YouTrack says.
type IssueMoves struct {
	Boards *Boards
	Store  MoveStore
	Movers Movers
	Writer MoveWriter
	Source BoardIssueSource
}

var _ MoveOutcomes = (*IssueMoves)(nil)

// Dismiss takes the note of a refused move off the card (KIN-641). A move on its way stays.
func (m *IssueMoves) Dismiss(ctx context.Context, actor auth.Principal, projectID, issueID string) error {
	b := m.Boards
	return b.Integrations.inTx(ctx, func(ctx context.Context) error {
		_, issue, err := b.issue(ctx, actor, projectID, issueID)
		if err != nil {
			return err
		}
		ok, err := m.Movers.CanEditIssues(ctx, projectID, actor.UserID)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrForbidden
		}
		return m.Store.DismissMove(ctx, projectID, issue.ID)
	})
}

// Move puts an issue into a state of the board. A card that is there already stays as it is.
func (m *IssueMoves) Move(ctx context.Context, actor auth.Principal, projectID, issueID, state string) error {
	b := m.Boards
	return b.Integrations.inTx(ctx, func(ctx context.Context) error {
		o, issue, err := b.issue(ctx, actor, projectID, issueID)
		if err != nil {
			return err
		}
		ok, err := m.Movers.CanEditIssues(ctx, projectID, actor.UserID)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrForbidden
		}
		known, err := m.knows(ctx, o, state)
		if err != nil {
			return err
		}
		if !known || !domain.Settable(o.sync.Schema.Field, state) {
			return &domain.ValidationError{Field: "state", Code: "state_unknown"}
		}
		if issue.State == state {
			return nil
		}
		key := "move/" + b.Integrations.NewID()
		if err := m.Store.SaveMove(ctx, domain.IssueMove{ProjectID: projectID, IssueID: issue.ID, Key: key, From: issue.State, To: state,
			By: actor.UserID, At: b.Integrations.Now().UTC()}); err != nil {
			return err
		}
		if err := m.Writer.Move(ctx, key, projectID, issue.ID, o.sync.Schema.Field, state); err != nil {
			return err
		}
		return b.Integrations.record(ctx, auditapp.UserActor(actor), KindYouTrackCardMoved, projectID, "project:"+projectID,
			map[string]string{"issue": issue.ID, "from": issue.State, "to": state})
	})
}

func (m *IssueMoves) knows(ctx context.Context, o opened, state string) (bool, error) {
	if len(o.sync.Schema.Columns) > 0 {
		return slices.ContainsFunc(o.sync.Schema.Columns, func(c domain.BoardColumn) bool { return slices.Contains(c.States, state) }), nil
	}
	f, err := m.Boards.Store.BoardFacets(ctx, o.projectID, true, maxBoardFacets)
	return slices.Contains(f.States, state), err
}

// MoveTaken implements MoveOutcomes: the issue is read again, because a workflow may have changed more than was asked for.
func (m *IssueMoves) MoveTaken(ctx context.Context, projectID, issueID, key string) error {
	return m.end(ctx, projectID, issueID, key, "", "")
}

// MoveRefused implements MoveOutcomes.
func (m *IssueMoves) MoveRefused(ctx context.Context, projectID, issueID, key, code string, cause error) error {
	var se *StatusError
	detail := ""
	if errors.As(cause, &se) && se.Permanent() {
		detail = se.Detail
	}
	return m.end(ctx, projectID, issueID, key, code, detail)
}

func (m *IssueMoves) end(ctx context.Context, projectID, issueID, key, refused, detail string) error {
	b := m.Boards
	st, err := b.Store.BoardSync(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // the copy went meanwhile
	}
	if err != nil {
		return err
	}
	// Only to show what YouTrack has now. Without an answer the next reading brings it. Not for a dead message: that is
	// told inside the outbox's transaction.
	var fresh *domain.BoardIssue
	if s, err := b.Integrations.YouTrackSettings(ctx); err == nil && refused != DeadCode {
		if i, err := m.Source.BoardIssue(ctx, s.BaseURL, s.Token, issueID, st.Schema.Field); err == nil {
			if own, ok := i.Of(st.ShortName); ok && own.ID == issueID {
				fresh = &own
			}
		}
	}
	return b.Integrations.inTx(ctx, func(ctx context.Context) error {
		return m.Store.EndMove(ctx, projectID, issueID, key, fresh, refused, detail)
	})
}
