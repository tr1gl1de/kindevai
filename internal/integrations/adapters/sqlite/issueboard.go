package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// This file implements app.BoardStore (KIN-377).

// SetBoardAccess says who sees the project's board.
func (r *Repository) SetBoardAccess(ctx context.Context, projectID string, a domain.BoardAccess, at time.Time) error {
	res, err := r.conn(ctx).ExecContext(ctx, "UPDATE project_youtrack SET board_access = ?, updated_at = ? WHERE project_id = ?",
		string(a), ts(at), projectID)
	return affected(res, err, "saving board access")
}

// BoardAccess returns who sees the project's board; domain.ErrNotFound when unbound.
func (r *Repository) BoardAccess(ctx context.Context, projectID string) (domain.BoardAccess, error) {
	var a string
	err := r.conn(ctx).QueryRowContext(ctx, "SELECT board_access FROM project_youtrack WHERE project_id = ?", projectID).Scan(&a)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reading board access: %w", err)
	}
	return domain.BoardAccess(a), nil
}

// ClearBoards removes every copy.
func (r *Repository) ClearBoards(ctx context.Context) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM youtrack_boards"); err != nil {
		return fmt.Errorf("removing youtrack issues: %w", err)
	}
	return nil
}

// DeleteBoard removes a project's copy.
func (r *Repository) DeleteBoard(ctx context.Context, projectID string) (bool, error) {
	n, err := rowsOf(r.conn(ctx).ExecContext(ctx, "DELETE FROM youtrack_boards WHERE project_id = ?", projectID))
	if err != nil {
		return false, fmt.Errorf("removing youtrack issues: %w", err)
	}
	return n > 0, nil
}

func rowsOf(res sql.Result, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// OpenBoard returns where the copy stands, starting one when the linked project has none. The version starts at the
// clock, so a copy that was removed and started again never repeats one.
func (r *Repository) OpenBoard(ctx context.Context, projectID, shortName string, at time.Time) (domain.BoardSync, error) {
	if _, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO youtrack_boards(project_id, short_name, version)
		SELECT project_id, short_name, ? FROM project_youtrack WHERE project_id = ? AND short_name = ?
		ON CONFLICT(project_id) DO NOTHING`, at.UnixMilli(), projectID, shortName); err != nil {
		return domain.BoardSync{}, fmt.Errorf("starting a youtrack board: %w", err)
	}
	b, err := r.BoardSync(ctx, projectID)
	if err == nil && b.ShortName != shortName {
		return domain.BoardSync{}, domain.ErrNotFound
	}
	return b, err
}

// BoardSync returns where the project's copy stands; domain.ErrNotFound when there is none.
func (r *Repository) BoardSync(ctx context.Context, projectID string) (domain.BoardSync, error) {
	var b domain.BoardSync
	var columns, problem string
	var columnsAt, ready, synced, reconciled, checked, retry sql.NullString
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT project_id, short_name, columns, columns_at, cursor, pass_skip, pass_newest,
		ready_at, synced_at, reconciled_at, truncated, checked_at, problem, failures, retry_at, version
		FROM youtrack_boards WHERE project_id = ?`, projectID).Scan(&b.ProjectID, &b.ShortName, &columns, &columnsAt, &b.Cursor,
		&b.PassSkip, &b.PassNewest, &ready, &synced, &reconciled, &b.Truncated, &checked, &problem, &b.Failures, &retry, &b.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return b, domain.ErrNotFound
	}
	if err != nil {
		return b, fmt.Errorf("reading youtrack board: %w", err)
	}
	b.Problem = domain.BoardProblem(problem)
	if columns != "" {
		if err := json.Unmarshal([]byte(columns), &b.Schema); err != nil {
			return b, fmt.Errorf("reading youtrack board columns: %w", err)
		}
	}
	for _, x := range []struct {
		from sql.NullString
		to   **time.Time
	}{{columnsAt, &b.SchemaAt}, {ready, &b.ReadyAt}, {synced, &b.SyncedAt}, {reconciled, &b.ReconciledAt}, {checked, &b.CheckedAt}, {retry, &b.RetryAt}} {
		if *x.to, err = parseNullTS(x.from); err != nil {
			return b, fmt.Errorf("reading youtrack board: %w", err)
		}
	}
	return b, nil
}

// SaveBoardSync updates where the copy stands; domain.ErrNotFound when it was removed meanwhile.
func (r *Repository) SaveBoardSync(ctx context.Context, b domain.BoardSync) error {
	columns, err := json.Marshal(b.Schema)
	if err != nil {
		return fmt.Errorf("encoding youtrack board columns: %w", err)
	}
	res, err := r.conn(ctx).ExecContext(ctx, `UPDATE youtrack_boards SET columns = ?, columns_at = ?, cursor = ?, pass_skip = ?,
		pass_newest = ?, ready_at = ?, synced_at = ?, reconciled_at = ?, truncated = ?, checked_at = ?, problem = ?, failures = ?,
		retry_at = ?, version = ? WHERE project_id = ? AND short_name = ?`,
		string(columns), nullTS(b.SchemaAt), b.Cursor, b.PassSkip, b.PassNewest, nullTS(b.ReadyAt), nullTS(b.SyncedAt),
		nullTS(b.ReconciledAt), b.Truncated, nullTS(b.CheckedAt), string(b.Problem), b.Failures, nullTS(b.RetryAt), b.Version,
		b.ProjectID, b.ShortName)
	return affected(res, err, "saving youtrack board")
}

// PutBoardIssues inserts or replaces issues and returns how many are new or different.
func (r *Repository) PutBoardIssues(ctx context.Context, projectID string, issues []domain.BoardIssue) (int, error) {
	changed := 0
	for _, i := range issues {
		tags, err := json.Marshal(i.Tags)
		if err != nil {
			return changed, fmt.Errorf("encoding issue tags: %w", err)
		}
		links, err := json.Marshal(append([]domain.BoardLink{}, i.Links...))
		if err != nil {
			return changed, fmt.Errorf("encoding issue links: %w", err)
		}
		n, err := rowsOf(r.conn(ctx).ExecContext(ctx, `INSERT INTO youtrack_issues(project_id, issue_id, number, summary, summary_fold, state, priority,
			assignee_login, assignee_name, tags, updated, resolved, restricted, links) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(project_id, issue_id) DO UPDATE SET summary = excluded.summary, summary_fold = excluded.summary_fold, state = excluded.state,
			priority = excluded.priority, assignee_login = excluded.assignee_login, assignee_name = excluded.assignee_name,
			tags = excluded.tags, updated = excluded.updated, resolved = excluded.resolved, restricted = excluded.restricted,
			links = excluded.links
			WHERE (summary, state, priority, assignee_login, assignee_name, tags, updated, resolved, restricted, links) IS NOT
			(excluded.summary, excluded.state, excluded.priority, excluded.assignee_login, excluded.assignee_name, excluded.tags,
			excluded.updated, excluded.resolved, excluded.restricted, excluded.links)`,
			projectID, i.ID, i.Number(), i.Summary, strings.ToLower(i.Summary), i.State, i.Priority, i.AssigneeLogin, i.AssigneeName, string(tags), i.Updated,
			i.Resolved, i.Restricted, string(links)))
		if err != nil {
			return changed, fmt.Errorf("saving youtrack issue: %w", err)
		}
		changed += n
	}
	if changed > 0 { // KIN-381: a card somebody moved waits for YouTrack's answer in its new place
		// A refusal is over once the issue has changed in YouTrack.
		if _, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM youtrack_moves WHERE project_id = ?1 AND refused <> '' AND EXISTS (SELECT 1 FROM youtrack_issues i
			WHERE i.project_id = ?1 AND i.issue_id = youtrack_moves.issue_id AND i.state <> youtrack_moves.from_state)`, projectID); err != nil {
			return changed, fmt.Errorf("saving youtrack issue: %w", err)
		}
		if err := r.showMoves(ctx, projectID); err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// DeleteBoardIssues removes issues and returns how many there were.
func (r *Repository) DeleteBoardIssues(ctx context.Context, projectID string, ids []string) (int, error) {
	gone := 0
	for _, id := range ids {
		n, err := rowsOf(r.conn(ctx).ExecContext(ctx, "DELETE FROM youtrack_issues WHERE project_id = ? AND issue_id = ?", projectID, id))
		if err != nil {
			return gone, fmt.Errorf("removing youtrack issue: %w", err)
		}
		gone += n
	}
	return gone, nil
}

// BoardIssueIDs lists the ids in the copy.
func (r *Repository) BoardIssueIDs(ctx context.Context, projectID string) ([]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT issue_id FROM youtrack_issues WHERE project_id = ?", projectID)
	if err != nil {
		return nil, fmt.Errorf("listing youtrack issues: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("listing youtrack issues: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing youtrack issues: %w", err)
	}
	return out, nil
}

// TrimBoardIssues keeps the limit most recently changed issues.
func (r *Repository) TrimBoardIssues(ctx context.Context, projectID string, limit int) (int, error) {
	n, err := rowsOf(r.conn(ctx).ExecContext(ctx, `DELETE FROM youtrack_issues WHERE project_id = ?1 AND issue_id IN (
		SELECT issue_id FROM youtrack_issues WHERE project_id = ?1 ORDER BY updated DESC, number DESC LIMIT -1 OFFSET ?2)`, projectID, limit))
	if err != nil {
		return 0, fmt.Errorf("trimming youtrack issues: %w", err)
	}
	return n, nil
}
