package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// This file implements app.BoardReader (KIN-378).

const boardIssueCols = "issue_id, summary, state, priority, assignee_login, assignee_name, tags, updated, resolved, restricted, links"

func scanBoardIssue(row scanner, more ...any) (domain.BoardIssue, error) {
	var i domain.BoardIssue
	var tags, links string
	err := row.Scan(append([]any{&i.ID, &i.Summary, &i.State, &i.Priority, &i.AssigneeLogin, &i.AssigneeName, &tags, &i.Updated,
		&i.Resolved, &i.Restricted, &links}, more...)...)
	if err == nil {
		err = json.Unmarshal([]byte(tags), &i.Tags)
	}
	if err == nil {
		err = json.Unmarshal([]byte(links), &i.Links)
	}
	return i, err
}

// boardWhere is the filter as a condition; ids go as one JSON argument, so their number has no limit.
func boardWhere(projectID string, s app.BoardSelect) (string, []any, error) {
	cond, args := []string{"project_id = ?"}, []any{projectID}
	add := func(c string, a ...any) {
		cond, args = append(cond, c), append(args, a...)
	}
	if !s.Restricted {
		add("restricted = 0")
	}
	switch s.Assignee {
	case "":
	case app.NoAssignee:
		add("assignee_login = ''")
	default:
		add("assignee_login = ?", s.Assignee)
	}
	if s.Priority != "" {
		add("priority = ?", s.Priority)
	}
	if s.State != "" {
		add("state = ?", s.State)
	}
	if s.Tag != "" {
		add("EXISTS (SELECT 1 FROM json_each(tags) WHERE value = ?)", s.Tag)
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(s.Query)) + "%"
	switch {
	case s.Number > 0 && s.Query != "":
		add(`(number = ? OR summary_fold LIKE ? ESCAPE '\')`, s.Number, like)
	case s.Number > 0:
		add("number = ?", s.Number)
	case s.Query != "":
		add(`summary_fold LIKE ? ESCAPE '\'`, like)
	}
	if s.ByID {
		ids, err := json.Marshal(append([]string{}, s.IDs...))
		if err != nil {
			return "", nil, err
		}
		add("issue_id IN (SELECT value FROM json_each(?))", string(ids))
	}
	return strings.Join(cond, " AND "), args, nil
}

// CountBoardIssues counts the selected issues by state.
func (r *Repository) CountBoardIssues(ctx context.Context, projectID string, s app.BoardSelect) ([]app.StateCount, error) {
	where, args, err := boardWhere(projectID, s)
	if err != nil {
		return nil, err
	}
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT state, resolved, count(*) FROM youtrack_issues WHERE "+where+
		" GROUP BY state, resolved ORDER BY state, resolved", args...)
	if err != nil {
		return nil, fmt.Errorf("counting youtrack issues: %w", err)
	}
	defer rows.Close()
	var out []app.StateCount
	for rows.Next() {
		var c app.StateCount
		if err := rows.Scan(&c.State, &c.Resolved, &c.Count); err != nil {
			return nil, fmt.Errorf("counting youtrack issues: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("counting youtrack issues: %w", err)
	}
	return out, nil
}

// BoardIssuesByState returns up to limit issues of each state, the newest change first.
func (r *Repository) BoardIssuesByState(ctx context.Context, projectID string, s app.BoardSelect, limit int) ([]domain.BoardIssue, error) {
	where, args, err := boardWhere(projectID, s)
	if err != nil {
		return nil, err
	}
	return r.boardIssues(ctx, "SELECT "+boardIssueCols+" FROM (SELECT *, row_number() OVER (PARTITION BY state ORDER BY updated DESC, number DESC) AS place"+
		" FROM youtrack_issues WHERE "+where+") WHERE place <= ? ORDER BY updated DESC, number DESC", append(args, limit)...)
}

// BoardIssueList returns a page of the selected issues, the newest change first.
func (r *Repository) BoardIssueList(ctx context.Context, projectID string, s app.BoardSelect, offset, limit int) ([]domain.BoardIssue, error) {
	where, args, err := boardWhere(projectID, s)
	if err != nil {
		return nil, err
	}
	return r.boardIssues(ctx, "SELECT "+boardIssueCols+" FROM youtrack_issues WHERE "+where+
		" ORDER BY updated DESC, number DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
}

func (r *Repository) boardIssues(ctx context.Context, query string, args ...any) ([]domain.BoardIssue, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading youtrack issues: %w", err)
	}
	defer rows.Close()
	var out []domain.BoardIssue
	for rows.Next() {
		i, err := scanBoardIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("reading youtrack issues: %w", err)
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading youtrack issues: %w", err)
	}
	return out, nil
}

// LinkStates implements app.BoardReader (KIN-688): the links of the issues to issues of the same copy, in one query. Unless
// owner, restricted issues count for nothing, and neither does a board that is closed to the project's members.
// CROSS JOIN keeps the order as written: SQLite would otherwise search o by the project alone, for every issue asked for.
func (r *Repository) LinkStates(ctx context.Context, keys []domain.IssueKey, owner bool) ([]domain.LinkState, error) {
	pairs := make([][2]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, [2]string{k.ProjectID, k.IssueID})
	}
	wanted, err := json.Marshal(pairs)
	if err != nil {
		return nil, fmt.Errorf("reading youtrack links: %w", err)
	}
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT s.project_id, s.issue_id, json_extract(l.value, '$.k'), s.resolved, o.resolved
		FROM json_each(?1) w
		CROSS JOIN youtrack_issues s ON s.project_id = json_extract(w.value, '$[0]') AND s.issue_id = json_extract(w.value, '$[1]')
		CROSS JOIN json_each(s.links) l
		CROSS JOIN youtrack_issues o ON o.project_id = s.project_id AND o.issue_id = json_extract(l.value, '$.id')
		WHERE ?2 OR (s.restricted = 0 AND o.restricted = 0 AND EXISTS (SELECT 1 FROM project_youtrack p
			WHERE p.project_id = s.project_id AND p.board_access = 'members'))`, string(wanted), owner)
	if err != nil {
		return nil, fmt.Errorf("reading youtrack links: %w", err)
	}
	defer rows.Close()
	var out []domain.LinkState
	for rows.Next() {
		var s domain.LinkState
		if err := rows.Scan(&s.Issue.ProjectID, &s.Issue.IssueID, &s.Kind, &s.SelfResolved, &s.Resolved); err != nil {
			return nil, fmt.Errorf("reading youtrack links: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading youtrack links: %w", err)
	}
	return out, nil
}

// StoredBoardIssue returns an issue of the copy; domain.ErrNotFound when it is not there.
func (r *Repository) StoredBoardIssue(ctx context.Context, projectID, issueID string) (domain.BoardIssue, error) {
	i, err := scanBoardIssue(r.conn(ctx).QueryRowContext(ctx, "SELECT "+boardIssueCols+" FROM youtrack_issues WHERE project_id = ? AND issue_id = ?",
		projectID, issueID))
	if errors.Is(err, sql.ErrNoRows) {
		return i, domain.ErrNotFound
	}
	if err != nil {
		return i, fmt.Errorf("reading youtrack issue: %w", err)
	}
	return i, nil
}

// BoardFacets lists the values the project's issues have, up to limit of each kind.
func (r *Repository) BoardFacets(ctx context.Context, projectID string, restricted bool, limit int) (app.BoardFacets, error) {
	f := app.BoardFacets{Assignees: []app.BoardPerson{}, Priorities: []string{}, Tags: []string{}, States: []string{}}
	from := " FROM youtrack_issues WHERE project_id = ?"
	if !restricted {
		from += " AND restricted = 0"
	}
	list := func(query string, take func(rows *sql.Rows) error) error {
		rows, err := r.conn(ctx).QueryContext(ctx, query+" LIMIT ?", projectID, limit)
		if err != nil {
			return fmt.Errorf("reading youtrack values: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := take(rows); err != nil {
				return fmt.Errorf("reading youtrack values: %w", err)
			}
		}
		return rows.Err()
	}
	into := func(dst *[]string) func(rows *sql.Rows) error {
		return func(rows *sql.Rows) error {
			var s string
			err := rows.Scan(&s)
			*dst = append(*dst, s)
			return err
		}
	}
	return f, errors.Join(
		list("SELECT assignee_login, max(assignee_name)"+from+" AND assignee_login <> '' GROUP BY assignee_login ORDER BY 2, 1", func(rows *sql.Rows) error {
			var p app.BoardPerson
			err := rows.Scan(&p.Login, &p.Name)
			f.Assignees = append(f.Assignees, p)
			return err
		}),
		list("SELECT DISTINCT priority"+from+" AND priority <> '' ORDER BY 1", into(&f.Priorities)),
		list("SELECT DISTINCT state"+from+" AND state <> '' ORDER BY 1", into(&f.States)),
		list("SELECT DISTINCT t.value FROM youtrack_issues i, json_each(i.tags) t WHERE i.project_id = ?"+
			map[bool]string{false: " AND i.restricted = 0"}[restricted]+" ORDER BY 1", into(&f.Tags)))
}

// HurryBoard makes the project's copy due at once, unless YouTrack asked for a pause.
func (r *Repository) HurryBoard(ctx context.Context, projectID string) error {
	_, err := r.conn(ctx).ExecContext(ctx, "UPDATE youtrack_boards SET checked_at = NULL, retry_at = NULL WHERE project_id = ? AND problem <> ?",
		projectID, string(domain.ProblemRateLimited))
	if err != nil {
		return fmt.Errorf("hurrying the youtrack board: %w", err)
	}
	return nil
}

// ForgetBoardIssue removes an issue that is gone in YouTrack from the copy.
func (r *Repository) ForgetBoardIssue(ctx context.Context, projectID, issueID string) error {
	n, err := r.DeleteBoardIssues(ctx, projectID, []string{issueID})
	if err != nil || n == 0 {
		return err
	}
	if _, err := r.conn(ctx).ExecContext(ctx, "UPDATE youtrack_boards SET version = version + 1 WHERE project_id = ?", projectID); err != nil {
		return fmt.Errorf("removing youtrack issue: %w", err)
	}
	return nil
}
