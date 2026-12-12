package app

import (
	"context"
	"errors"
	"slices"
	"strconv"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Notifications about a card's new blocker (KIN-249, RFC KB KIN-A-34 §6): a person put the card into a blocked
// column, or linked it to an open card that blocks it. Other moves and edits tell nobody; a blocked, failed or
// finished agent task is the workflow's own notification (KIN-144).

// CardBlocked is a card's new blocker and the people it concerns.
type CardBlocked struct {
	ID        string // the blocker (Blocker.ID) and when it appeared
	ProjectID string
	CardID    string
	CardKey   string
	Title     string
	// BlockedBy and BlockedByID are the open card it waits for ("": the card sits in a blocked column).
	BlockedBy   string
	BlockedByID string
	// People are who can lift it and the card's assignee; empty: nobody in particular, so the Owners.
	People []string
	Actor  string // the user who caused it
}

// Notifier announces a card's new blocker in the caller's transaction (adapter in internal/tracker/adapters/notify).
type Notifier interface {
	CardBlocked(ctx context.Context, e CardBlocked) error
}

func (s *Service) cardBlocked(a projects.Actor, st domain.Settings, card domain.Issue, blocker string) CardBlocked {
	return CardBlocked{ID: blocker + "/" + strconv.FormatInt(s.Now().UnixNano(), 10), ProjectID: card.ProjectID,
		CardID: card.ID, CardKey: card.Key(st.Key).String(), Title: card.Title, Actor: a.UserID}
}

// notifyManual announces a card a person put into a blocked column, unless something else already explains why it is
// there (the rule of the manual blocker in the Blockers read model). It waits for its assignee, else its author.
func (s *Service) notifyManual(ctx context.Context, a projects.Actor, st domain.Settings, card domain.Issue) error {
	if s.Notifier == nil || st.Provider != domain.ProviderLocal {
		return nil
	}
	if card.BlockedNote == "" {
		open, err := s.Repo.OpenBlockers(ctx, []string{card.ID})
		if err != nil {
			return err
		}
		ts, err := s.tasks(ctx, []string{card.ID})
		if err != nil {
			return err
		}
		if len(open[card.ID]) > 0 || ts[card.ID].BlockReason != "" {
			return nil
		}
	}
	e := s.cardBlocked(a, st, card, string(BlockerManual)+"/"+card.ID)
	if e.People = nonEmpty(card.Assignee.UserID()); len(e.People) == 0 {
		e.People = nonEmpty(card.CreatedBy)
	}
	return s.Notifier.CardBlocked(ctx, e)
}

// notifyDependency announces that card now waits for the card blocker: to whoever must finish it and to the blocked
// card's assignee. Nobody is told when either card is done, or when only the AI agent is concerned.
func (s *Service) notifyDependency(ctx context.Context, a projects.Actor, st domain.Settings, card, blocker domain.Issue) error {
	if s.Notifier == nil || st.Provider != domain.ProviderLocal {
		return nil
	}
	held, err := s.StillBlocked(ctx, card.ID, blocker.ID)
	if err != nil || !held {
		return err
	}
	e := s.cardBlocked(a, st, card, string(BlockerDependency)+"/"+card.ID+"/"+blocker.ID)
	e.BlockedBy, e.BlockedByID = blocker.Key(st.Key).String(), blocker.ID
	e.People = nonEmpty(blocker.Assignee.UserID(), card.Assignee.UserID())
	if len(e.People) == 0 && blocker.Assignee.IsAgent() {
		return nil
	}
	return s.Notifier.CardBlocked(ctx, e)
}

// StillBlocked reports whether the card is still held: by the open card blockedByID, or, when that is empty, by
// sitting in a blocked column. A deleted card, a done one and one of a project that left the local tracker are not.
// Trusted: for the notifier.
func (s *Service) StillBlocked(ctx context.Context, cardID, blockedByID string) (bool, error) {
	card, err := s.Repo.Issue(ctx, cardID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	st, err := s.Repo.Settings(ctx, card.ProjectID)
	if err != nil || st.Provider != domain.ProviderLocal {
		return false, err
	}
	_, cols, err := s.columnsByID(ctx, card.ProjectID)
	if err != nil {
		return false, err
	}
	cat := cols[card.ColumnID].Category
	if blockedByID == "" || cat == domain.CategoryDone {
		return cat == domain.CategoryBlocked, nil
	}
	open, err := s.Repo.OpenBlockers(ctx, []string{cardID})
	return slices.Contains(open[cardID], blockedByID), err
}
