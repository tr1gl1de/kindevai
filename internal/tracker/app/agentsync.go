package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// AgentSync is the workflow's write-back to a local card (KIN-242, RFC KB KIN-A-34 §3.5): a state change of the
// card's task moves the card by the project's state map, the agent's notes become agent comments, and the planner
// reads the card's context package. Everything runs in the caller's (the workflow's) transaction: no outbox, no
// external call. Agent comments never change other card fields (§11).
type AgentSync struct {
	Repo  AgentStore
	NewID func() string
	Now   func() time.Time
}

// AgentStore is the part of the tracker Repository the agent's write-back and Run with agent use (the KIN-241
// repository implements it).
type AgentStore interface {
	Settings(ctx context.Context, projectID string) (domain.Settings, error)
	SettingsByKey(ctx context.Context, key domain.Key) (domain.Settings, error)
	BumpBoard(ctx context.Context, projectID string) error
	Columns(ctx context.Context, projectID string) ([]domain.Column, error)
	IssueByNumber(ctx context.Context, projectID string, number int) (domain.Issue, error)
	IssuesByIDs(ctx context.Context, ids []string) ([]domain.Issue, error)
	SaveIssue(ctx context.Context, i *domain.Issue) error
	LastRank(ctx context.Context, columnID, exceptID string) (domain.Rank, error)
	Respread(ctx context.Context, columnID string) error
	Links(ctx context.Context, issueID string) ([]domain.Link, error)
	OpenBlockers(ctx context.Context, issueIDs []string) (map[string][]string, error)
	RecentHumanComments(ctx context.Context, issueID string, limit int) ([]domain.Comment, error)
	SaveComment(ctx context.Context, c domain.Comment) error
	AppendEvents(ctx context.Context, events []domain.IssueEvent) error
	// CardStamp is what the agent would read of the card: its version, comments and files (KIN-385).
	CardStamp(ctx context.Context, issueID string) (domain.CardStamp, error)
}

// ActorAgent is the history feed's actor of the agent's changes.
const ActorAgent = "agent"

// Context package limits of a card (the workflow bounds the whole package again).
const (
	maxContextComments     = 20
	maxContextCommentBytes = 4 << 10
)

// card resolves a local card of the project by its key; ok is false when the project does not use the local
// tracker (the write is not for it) or the card is gone.
func (s *AgentSync) card(ctx context.Context, projectID, key string) (domain.Settings, domain.Issue, bool, error) {
	k, err := domain.ParseIssueKey(key)
	if err != nil {
		return domain.Settings{}, domain.Issue{}, false, nil
	}
	st, err := s.Repo.Settings(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return st, domain.Issue{}, false, nil
	}
	if err != nil {
		return st, domain.Issue{}, false, err
	}
	if st.Provider != domain.ProviderLocal || st.Key != k.Key {
		return st, domain.Issue{}, false, nil
	}
	i, err := s.Repo.IssueByNumber(ctx, projectID, k.Number)
	if errors.Is(err, domain.ErrNotFound) {
		return st, i, false, nil
	}
	return st, i, err == nil, err
}

// TaskState moves the card of a task that changed state to the first column of the category the project's state
// map gives (a cancelled task leaves it where it is; a card already in a column of that category stays there). The
// board version advances either way: the board shows the card's task state, so polling clients reload it.
func (s *AgentSync) TaskState(ctx context.Context, projectID, key, taskState string) error {
	st, card, ok, err := s.card(ctx, projectID, key)
	if err != nil || !ok {
		return err
	}
	if err := s.moveCard(ctx, st, card, key, taskState); err != nil {
		return err
	}
	return s.Repo.BumpBoard(ctx, projectID)
}

func (s *AgentSync) moveCard(ctx context.Context, st domain.Settings, card domain.Issue, key, taskState string) error {
	projectID := st.ProjectID
	cat, move := domain.CategoryForTaskState(taskState, st.StateMap)
	if !move {
		return nil
	}
	cols, err := s.Repo.Columns(ctx, projectID)
	if err != nil {
		return err
	}
	target, ok := domain.FirstColumnOf(cols, cat)
	if !ok {
		return nil // the board has no column of that category: the card stays
	}
	for _, c := range cols {
		if c.ID == card.ColumnID && c.Category == cat {
			return nil
		}
	}
	rank, err := s.endOf(ctx, target.ID)
	if err != nil {
		return err
	}
	from, now := card.ColumnID, s.Now().UTC()
	card.ColumnID, card.Rank, card.UpdatedAt = target.ID, rank, now
	if err := s.Repo.SaveIssue(ctx, &card); err != nil {
		return fmt.Errorf("moving card %s: %w", key, err)
	}
	return s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: card.ID, At: now, Actor: ActorAgent,
		Field: "column", Old: from, New: target.ID}})
}

// endOf is a rank after the column's last card (the ranks are spread once when the space runs out).
func (s *AgentSync) endOf(ctx context.Context, columnID string) (domain.Rank, error) {
	for range 2 {
		last, err := s.Repo.LastRank(ctx, columnID, "")
		if err != nil {
			return "", err
		}
		r, err := domain.RankBetween(last, "")
		if !errors.Is(err, domain.ErrRankExhausted) {
			return r, err
		}
		if err := s.Repo.Respread(ctx, columnID); err != nil {
			return "", err
		}
	}
	return "", domain.ErrRankExhausted
}

// Comment adds the agent's note (plan, outcome, documentation) to the card as an agent comment of the task.
func (s *AgentSync) Comment(ctx context.Context, projectID, key, taskID, text string) error {
	_, card, ok, err := s.card(ctx, projectID, key)
	if err != nil || !ok {
		return err
	}
	c := domain.Comment{ID: s.NewID(), IssueID: card.ID, AuthorKind: domain.AuthorAgent, TaskID: taskID,
		Body: cutBytes(strings.TrimSpace(text), domain.MaxCommentBytes), CreatedAt: s.Now().UTC()}
	if err := c.Validate(); err != nil {
		return nil // nothing printable to say (the workflow's notes are its own text)
	}
	if err := s.Repo.SaveComment(ctx, c); err != nil {
		return fmt.Errorf("agent comment on %s: %w", key, err)
	}
	return s.Repo.BumpBoard(ctx, projectID)
}

// Context is a card's context package for the planner (untrusted text): the description, the latest human
// comments and the linked cards. The workflow fences it as tracker-issue.
func (s *AgentSync) Context(ctx context.Context, projectID, key string) (string, error) {
	st, card, ok, err := s.card(ctx, projectID, key)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("card %s: %w", key, domain.ErrNotFound)
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(card.Description))
	human, err := s.Repo.RecentHumanComments(ctx, card.ID, maxContextComments)
	if err != nil {
		return "", err
	}
	if len(human) > 0 {
		b.WriteString("\n\nComments:\n")
		for _, c := range human {
			fmt.Fprintf(&b, "- %s: %s\n", c.CreatedAt.UTC().Format(time.DateOnly),
				cutBytes(strings.TrimSpace(c.Body), maxContextCommentBytes))
		}
	}
	links, err := s.Repo.Links(ctx, card.ID)
	if err != nil {
		return "", err
	}
	if len(links) > 0 {
		lines, err := s.linkLines(ctx, st.Key, card.ID, links)
		if err != nil {
			return "", err
		}
		b.WriteString("\n\nLinks:\n" + lines)
	}
	return strings.TrimSpace(b.String()), nil
}

func (s *AgentSync) linkLines(ctx context.Context, key domain.Key, self string, links []domain.Link) (string, error) {
	ids := make([]string, 0, len(links))
	for _, l := range links {
		other := l.To
		if other == self {
			other = l.From
		}
		ids = append(ids, other)
	}
	cards, err := s.Repo.IssuesByIDs(ctx, ids)
	if err != nil {
		return "", err
	}
	byID := make(map[string]domain.Issue, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	var b strings.Builder
	for i, l := range links {
		other, ok := byID[ids[i]]
		if !ok {
			continue
		}
		rel := "relates to"
		switch {
		case l.Kind == domain.LinkBlocks && l.From == self:
			rel = "blocks"
		case l.Kind == domain.LinkBlocks:
			rel = "is blocked by"
		case l.Kind == domain.LinkParent && l.From == self:
			rel = "is the parent of"
		case l.Kind == domain.LinkParent:
			rel = "is a subtask of"
		}
		fmt.Fprintf(&b, "- %s %s: %s\n", rel, other.Key(key), other.Title)
	}
	return b.String(), nil
}

// cutBytes cuts s to at most n bytes on a rune boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
