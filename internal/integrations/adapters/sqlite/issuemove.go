package sqlite

import (
	"context"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// This file implements app.MoveStore (KIN-381).

func (r *Repository) bumpBoard(ctx context.Context, projectID string) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "UPDATE youtrack_boards SET version = version + 1 WHERE project_id = ?", projectID); err != nil {
		return fmt.Errorf("changing the youtrack board: %w", err)
	}
	return nil
}

// SaveMove stores a move and shows the issue in its new state.
func (r *Repository) SaveMove(ctx context.Context, m domain.IssueMove) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO youtrack_moves(project_id, issue_id, key, from_state, to_state, moved_by, moved_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(project_id, issue_id) DO UPDATE SET key = excluded.key,
		from_state = CASE WHEN refused = '' THEN from_state ELSE excluded.from_state END, to_state = excluded.to_state,
		refused = '', detail = '', moved_by = excluded.moved_by, moved_at = excluded.moved_at`,
		m.ProjectID, m.IssueID, m.Key, m.From, m.To, m.By, ts(m.At)); err != nil {
		return fmt.Errorf("saving a card's move: %w", err)
	}
	if err := r.showMoves(ctx, m.ProjectID); err != nil {
		return err
	}
	return r.bumpBoard(ctx, m.ProjectID)
}

// showMoves keeps the issues whose move is on its way in their new state, whatever YouTrack still says.
func (r *Repository) showMoves(ctx context.Context, projectID string) error {
	_, err := r.conn(ctx).ExecContext(ctx, `UPDATE youtrack_issues SET state = m.to_state FROM youtrack_moves m
		WHERE m.project_id = youtrack_issues.project_id AND m.issue_id = youtrack_issues.issue_id AND m.refused = ''
		AND youtrack_issues.project_id = ?`, projectID)
	if err != nil {
		return fmt.Errorf("showing moved cards: %w", err)
	}
	return nil
}

// EndMove ends the move with the key, unless a newer one took its place. The first reason stays: a refused write is buried by
// the outbox afterwards, which tells its end once more.
func (r *Repository) EndMove(ctx context.Context, projectID, issueID, key string, i *domain.BoardIssue, refused, detail string) error {
	query, args := "DELETE FROM youtrack_moves WHERE project_id = ? AND issue_id = ? AND key = ?", []any{projectID, issueID, key}
	if refused != "" {
		query, args = "UPDATE youtrack_moves SET refused = ?, detail = ?, from_state = coalesce(?, from_state) WHERE project_id = ? AND issue_id = ? AND key = ? AND refused = ''",
			[]any{refused, detail, nil, projectID, issueID, key}
		if i != nil { // where the card is back: the refusal stays until the issue leaves this state
			args[2] = i.State
		}
	}
	n, err := rowsOf(r.conn(ctx).ExecContext(ctx, query, args...))
	if err != nil {
		return fmt.Errorf("ending a card's move: %w", err)
	}
	if n == 0 {
		return nil
	}
	switch {
	case i != nil:
		_, err = r.PutBoardIssues(ctx, projectID, []domain.BoardIssue{*i})
	case refused != "":
		_, err = r.conn(ctx).ExecContext(ctx, `UPDATE youtrack_issues SET state = (SELECT from_state FROM youtrack_moves WHERE key = ?1)
			WHERE project_id = ?2 AND issue_id = ?3 AND state = (SELECT to_state FROM youtrack_moves WHERE key = ?1)`, key, projectID, issueID)
	}
	if err != nil {
		return fmt.Errorf("ending a card's move: %w", err)
	}
	return r.bumpBoard(ctx, projectID)
}

// DismissMove removes the issue's refused move; one on its way stays.
func (r *Repository) DismissMove(ctx context.Context, projectID, issueID string) error {
	n, err := rowsOf(r.conn(ctx).ExecContext(ctx, "DELETE FROM youtrack_moves WHERE project_id = ? AND issue_id = ? AND refused <> ''",
		projectID, issueID))
	if err != nil {
		return fmt.Errorf("dismissing a card's move: %w", err)
	}
	if n == 0 {
		return nil
	}
	return r.bumpBoard(ctx, projectID)
}

// BoardMoves lists the project's moves that are on their way or were refused.
func (r *Repository) BoardMoves(ctx context.Context, projectID string) (map[string]domain.IssueMove, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT issue_id, key, from_state, to_state, refused, detail, moved_by, moved_at
		FROM youtrack_moves WHERE project_id = ?`, projectID)
	if err != nil {
		return nil, fmt.Errorf("reading moved cards: %w", err)
	}
	defer rows.Close()
	out := map[string]domain.IssueMove{}
	for rows.Next() {
		m := domain.IssueMove{ProjectID: projectID}
		var at string
		if err := rows.Scan(&m.IssueID, &m.Key, &m.From, &m.To, &m.Refused, &m.Detail, &m.By, &at); err != nil {
			return nil, fmt.Errorf("reading moved cards: %w", err)
		}
		if m.At, err = parseTS(at); err != nil {
			return nil, fmt.Errorf("reading moved cards: %w", err)
		}
		out[m.IssueID] = m
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading moved cards: %w", err)
	}
	return out, nil
}
