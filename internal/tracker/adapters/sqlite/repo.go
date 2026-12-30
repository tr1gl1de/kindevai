// Package sqlite implements the tracker repository (internal/tracker/app.Repository) on the Control Plane SQLite
// database (tables of migration 0063). Every statement runs on db.Conn(ctx), so it joins the caller's transaction.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// tsFormat is fixed-width UTC so timestamps sort correctly as text.
const tsFormat = "2006-01-02T15:04:05.000000000Z07:00"

// batch keeps one IN (...) list well under SQLite's bound-parameter limit.
const batch = 500

// Repository stores the tracker's aggregates.
type Repository struct{ db *sql.DB }

var _ app.Repository = (*Repository)(nil)

// New returns a repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func (r *Repository) conn(ctx context.Context) db.Executor { return db.Conn(ctx, r.db) }

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func nullTS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func anys(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// chunks calls fn with the ids in batches.
func chunks(ids []string, fn func(part []string) error) error {
	for start := 0; start < len(ids); start += batch {
		if err := fn(ids[start:min(start+batch, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

// ---- settings and columns

const settingsCols = "project_id, provider, key, next_seq, board_version, COALESCE(auto_run_column_id, ''), state_map, updated_at"

func scanSettings(row *sql.Row) (domain.Settings, error) {
	var s domain.Settings
	var provider, key, stateMap, updated string
	err := row.Scan(&s.ProjectID, &provider, &key, &s.NextSeq, &s.BoardVersion, &s.AutoRunColumnID, &stateMap, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Settings{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Settings{}, fmt.Errorf("reading tracker settings: %w", err)
	}
	s.Provider, s.Key, s.UpdatedAt = domain.Provider(provider), domain.Key(key), parseTS(updated)
	s.StateMap = map[string]domain.Category{}
	if err := json.Unmarshal([]byte(stateMap), &s.StateMap); err != nil {
		return domain.Settings{}, fmt.Errorf("reading tracker state map: %w", err)
	}
	return s, nil
}

// Settings loads a project's tracker settings.
func (r *Repository) Settings(ctx context.Context, projectID string) (domain.Settings, error) {
	return scanSettings(r.conn(ctx).QueryRowContext(ctx, "SELECT "+settingsCols+" FROM tracker_settings WHERE project_id = ?", projectID))
}

// AnyOnYouTrack reports whether any project takes its tasks from YouTrack (the Overview's integrations, KIN-268).
func (r *Repository) AnyOnYouTrack(ctx context.Context) (bool, error) {
	var ok bool
	err := r.conn(ctx).QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tracker_settings WHERE provider = ?)",
		string(domain.ProviderYouTrack)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking trackers: %w", err)
	}
	return ok, nil
}

// SettingsByKey finds the settings with the key.
func (r *Repository) SettingsByKey(ctx context.Context, key domain.Key) (domain.Settings, error) {
	return scanSettings(r.conn(ctx).QueryRowContext(ctx, "SELECT "+settingsCols+" FROM tracker_settings WHERE key = ?", string(key)))
}

// SaveSettings creates the row or updates it, bumping the board version; a key used by another project is
// domain.ErrKeyTaken.
func (r *Repository) SaveSettings(ctx context.Context, s *domain.Settings) error {
	sm, err := json.Marshal(s.StateMap)
	if err != nil {
		return err
	}
	if s.StateMap == nil {
		sm = []byte("{}")
	}
	var autoRun any
	if s.AutoRunColumnID != "" {
		autoRun = s.AutoRunColumnID
	}
	var version int64
	err = r.conn(ctx).QueryRowContext(ctx, `INSERT INTO tracker_settings(project_id, provider, key, next_seq, board_version,
		auto_run_column_id, state_map, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?, ?)
		ON CONFLICT(project_id) DO UPDATE SET provider = excluded.provider, key = excluded.key,
		  next_seq = excluded.next_seq, board_version = tracker_settings.board_version + 1,
		  auto_run_column_id = excluded.auto_run_column_id, state_map = excluded.state_map, updated_at = excluded.updated_at
		RETURNING board_version`,
		s.ProjectID, string(s.Provider), string(s.Key), s.NextSeq, autoRun, string(sm), ts(s.UpdatedAt)).Scan(&version)
	if db.IsUniqueViolation(err) {
		return domain.ErrKeyTaken
	}
	if err != nil {
		return fmt.Errorf("saving tracker settings: %w", err)
	}
	s.BoardVersion = version
	return nil
}

// BumpBoard advances the board version.
func (r *Repository) BumpBoard(ctx context.Context, projectID string) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "UPDATE tracker_settings SET board_version = board_version + 1 WHERE project_id = ?",
		projectID); err != nil {
		return fmt.Errorf("bumping the board version: %w", err)
	}
	return nil
}

// Columns lists a project's columns by position.
func (r *Repository) Columns(ctx context.Context, projectID string) ([]domain.Column, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT id, project_id, name, position, category, COALESCE(wip_limit, 0), created_at
		FROM tracker_columns WHERE project_id = ? ORDER BY position, id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing columns: %w", err)
	}
	defer rows.Close()
	var out []domain.Column
	for rows.Next() {
		var c domain.Column
		var cat, created string
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.Name, &c.Position, &cat, &c.WIPLimit, &created); err != nil {
			return nil, fmt.Errorf("listing columns: %w", err)
		}
		c.Category, c.CreatedAt = domain.Category(cat), parseTS(created)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveColumns makes cols the project's columns: updates kept ones, inserts new ones and deletes the rest; deleting a
// column that still has cards is domain.ErrColumnNotEmpty.
func (r *Repository) SaveColumns(ctx context.Context, projectID string, cols []domain.Column) error {
	ex := r.conn(ctx)
	keep := make([]string, 0, len(cols))
	for _, c := range cols {
		keep = append(keep, c.ID)
	}
	q := "DELETE FROM tracker_columns WHERE project_id = ?"
	if len(keep) > 0 {
		q += " AND id NOT IN (" + placeholders(len(keep)) + ")"
	}
	if _, err := ex.ExecContext(ctx, q, append([]any{projectID}, anys(keep)...)...); err != nil {
		if db.IsForeignKeyViolation(err) {
			return domain.ErrColumnNotEmpty
		}
		return fmt.Errorf("deleting columns: %w", err)
	}
	for _, c := range cols {
		var wip any
		if c.WIPLimit > 0 {
			wip = c.WIPLimit
		}
		_, err := ex.ExecContext(ctx, `INSERT INTO tracker_columns(id, project_id, name, position, category, wip_limit, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, position = excluded.position, category = excluded.category,
			  wip_limit = excluded.wip_limit WHERE tracker_columns.project_id = excluded.project_id`,
			c.ID, projectID, c.Name, c.Position, string(c.Category), wip, ts(c.CreatedAt))
		if err != nil {
			return fmt.Errorf("saving column: %w", err)
		}
	}
	return nil
}

// ColumnCounts counts the cards per column.
func (r *Repository) ColumnCounts(ctx context.Context, projectID string) (map[string]int, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT column_id, count(*) FROM tracker_issues WHERE project_id = ? GROUP BY column_id", projectID)
	if err != nil {
		return nil, fmt.Errorf("counting cards: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// CountIssues counts a project's cards.
func (r *Repository) CountIssues(ctx context.Context, projectID string) (int, error) {
	var n int
	err := r.conn(ctx).QueryRowContext(ctx, "SELECT count(*) FROM tracker_issues WHERE project_id = ?", projectID).Scan(&n)
	return n, err
}

// ---- issues

// issueCols: the card without the description (desc chooses it), labels as a comma list.
func issueCols(desc bool) string {
	d := "''"
	if desc {
		d = "i.description"
	}
	return `i.id, i.project_id, i.number, i.column_id, i.rank, i.title, ` + d + `, i.priority, i.assignee, i.estimate_minutes,
	  i.blocked_note, i.repository, COALESCE(i.created_by, ''), i.created_at, i.updated_at, i.version,
	  COALESCE((SELECT group_concat(label_id) FROM tracker_issue_labels l WHERE l.issue_id = i.id), '')`
}

type scanner interface{ Scan(dest ...any) error }

func scanIssue(s scanner) (domain.Issue, error) {
	var i domain.Issue
	var rank, prio, assignee, created, updated, labels string
	var est sql.NullInt64
	if err := s.Scan(&i.ID, &i.ProjectID, &i.Number, &i.ColumnID, &rank, &i.Title, &i.Description, &prio, &assignee,
		&est, &i.BlockedNote, &i.Repository, &i.CreatedBy, &created, &updated, &i.Version, &labels); err != nil {
		return domain.Issue{}, err
	}
	i.Rank, i.Priority, i.Assignee = domain.Rank(rank), domain.Priority(prio), domain.Assignee(assignee)
	i.CreatedAt, i.UpdatedAt = parseTS(created), parseTS(updated)
	if est.Valid {
		m := int(est.Int64)
		i.EstimateMinutes = &m
	}
	i.Labels = []string{}
	if labels != "" {
		i.Labels = strings.Split(labels, ",")
	}
	return i, nil
}

func (r *Repository) issues(ctx context.Context, q string, args ...any) ([]domain.Issue, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing cards: %w", err)
	}
	defer rows.Close()
	var out []domain.Issue
	for rows.Next() {
		i, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("listing cards: %w", err)
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (r *Repository) one(ctx context.Context, where string, args ...any) (domain.Issue, error) {
	i, err := scanIssue(r.conn(ctx).QueryRowContext(ctx, "SELECT "+issueCols(true)+" FROM tracker_issues i WHERE "+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Issue{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Issue{}, fmt.Errorf("reading card: %w", err)
	}
	return i, nil
}

// Issue loads a card.
func (r *Repository) Issue(ctx context.Context, id string) (domain.Issue, error) {
	return r.one(ctx, "i.id = ?", id)
}

// IssueByRequestKey finds the card the creator's submission with the key made in the project (KIN-397), however old;
// domain.ErrNotFound if there is none.
func (r *Repository) IssueByRequestKey(ctx context.Context, projectID, createdBy, key string) (domain.Issue, error) {
	i, err := r.one(ctx, "i.project_id = ? AND i.created_by = ? AND i.request_key = ?", projectID, createdBy, key)
	i.RequestKey = key
	return i, err
}

// ForgetIssueRequestKey lets go of the key of the card's submission: a key past its window may create anew (KIN-397).
func (r *Repository) ForgetIssueRequestKey(ctx context.Context, issueID string) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "UPDATE tracker_issues SET request_key = NULL WHERE id = ?", issueID); err != nil {
		return fmt.Errorf("forgetting the request key: %w", err)
	}
	return nil
}

// IssueByNumber loads a card by its number in the project.
func (r *Repository) IssueByNumber(ctx context.Context, projectID string, number int) (domain.Issue, error) {
	return r.one(ctx, "i.project_id = ? AND i.number = ?", projectID, number)
}

// IssuesByIDs loads cards without descriptions.
func (r *Repository) IssuesByIDs(ctx context.Context, ids []string) ([]domain.Issue, error) {
	var out []domain.Issue
	err := chunks(ids, func(part []string) error {
		is, err := r.issues(ctx, "SELECT "+issueCols(false)+" FROM tracker_issues i WHERE i.id IN ("+placeholders(len(part))+")", anys(part)...)
		out = append(out, is...)
		return err
	})
	return out, err
}

func estimateArg(m *int) any {
	if m == nil {
		return nil
	}
	return *m
}

func nullUser(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// CreateIssue inserts a card with version 1.
func (r *Repository) CreateIssue(ctx context.Context, i *domain.Issue) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, description,
		priority, assignee, estimate_minutes, blocked_note, repository, created_by, created_at, updated_at, version, request_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		i.ID, i.ProjectID, i.Number, i.ColumnID, string(i.Rank), i.Title, i.Description, string(i.Priority),
		string(i.Assignee), estimateArg(i.EstimateMinutes), i.BlockedNote, i.Repository, nullUser(i.CreatedBy), ts(i.CreatedAt),
		ts(i.UpdatedAt), nullUser(i.RequestKey))
	if db.IsUniqueViolation(err) {
		return domain.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("creating card: %w", err)
	}
	i.Version = 1
	return r.setLabels(ctx, i.ID, i.Labels)
}

func (r *Repository) setLabels(ctx context.Context, issueID string, labels []string) error {
	ex := r.conn(ctx)
	if _, err := ex.ExecContext(ctx, "DELETE FROM tracker_issue_labels WHERE issue_id = ?", issueID); err != nil {
		return fmt.Errorf("saving card labels: %w", err)
	}
	for _, l := range labels {
		if _, err := ex.ExecContext(ctx, "INSERT INTO tracker_issue_labels(issue_id, label_id) VALUES (?, ?)", issueID, l); err != nil {
			return fmt.Errorf("saving card labels: %w", err)
		}
	}
	return nil
}

// SaveIssue updates a card if its version is still i.Version (else domain.ErrConflict) and advances the version.
func (r *Repository) SaveIssue(ctx context.Context, i *domain.Issue) error {
	res, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_issues SET column_id = ?, rank = ?, title = ?, description = ?,
		priority = ?, assignee = ?, estimate_minutes = ?, blocked_note = ?, repository = ?, updated_at = ?, version = version + 1
		WHERE id = ? AND version = ?`,
		i.ColumnID, string(i.Rank), i.Title, i.Description, string(i.Priority), string(i.Assignee),
		estimateArg(i.EstimateMinutes), i.BlockedNote, i.Repository, ts(i.UpdatedAt), i.ID, i.Version)
	if err != nil {
		return fmt.Errorf("saving card: %w", err)
	}
	if err := r.affected(ctx, res, i.ID); err != nil {
		return err
	}
	i.Version++
	return r.setLabels(ctx, i.ID, i.Labels)
}

// affected maps "no row changed" onto ErrNotFound or ErrConflict.
func (r *Repository) affected(ctx context.Context, res sql.Result, id string) error {
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 1 {
		return nil
	}
	if _, err := r.Issue(ctx, id); err != nil {
		return err
	}
	return domain.ErrConflict
}

// DeleteIssue deletes a card at the given version.
func (r *Repository) DeleteIssue(ctx context.Context, id string, version int64) error {
	res, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM tracker_issues WHERE id = ? AND version = ?", id, version)
	if err != nil {
		return fmt.Errorf("deleting card: %w", err)
	}
	return r.affected(ctx, res, id)
}

// openBlockerSQL: a blocks link whose blocking card is not in a done column (bind: the blocked card).
const openBlockerSQL = `SELECT 1 FROM tracker_links k JOIN tracker_issues b ON b.id = k.from_issue
	JOIN tracker_columns bc ON bc.id = b.column_id
	WHERE k.to_issue = i.id AND k.kind = 'blocks' AND bc.category != 'done'`

// Board lists the filtered cards by column position and rank; done columns keep their newest DoneLimit cards.
func (r *Repository) Board(ctx context.Context, f app.BoardFilter) ([]domain.Issue, error) {
	where := []string{"i.project_id = ?"}
	args := []any{f.ProjectID}
	switch {
	case f.Unassigned:
		where = append(where, "i.assignee = ''")
	case f.Assignee != "":
		where, args = append(where, "i.assignee = ?"), append(args, string(f.Assignee))
	}
	if f.Priority != "" {
		where, args = append(where, "i.priority = ?"), append(args, string(f.Priority))
	}
	if f.LabelID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM tracker_issue_labels l WHERE l.issue_id = i.id AND l.label_id = ?)")
		args = append(args, f.LabelID)
	}
	if f.BlockedOnly {
		where = append(where, "(c.category = 'blocked' OR EXISTS ("+openBlockerSQL+"))")
	}
	if f.Number > 0 {
		where, args = append(where, "i.number = ?"), append(args, f.Number)
	}
	if f.Query != "" {
		where = append(where, `i.title LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeEscape(f.Query)+"%")
	}
	limit := f.DoneLimit
	if limit <= 0 {
		limit = app.DefaultDoneLimit
	}
	q := `SELECT ` + issueCols(false) + ` FROM (
		SELECT i.id, c.position AS pos, c.category AS cat,
		  row_number() OVER (PARTITION BY i.column_id ORDER BY i.updated_at DESC, i.id) AS recent
		FROM tracker_issues i JOIN tracker_columns c ON c.id = i.column_id
		WHERE ` + strings.Join(where, " AND ") + `
	) s JOIN tracker_issues i ON i.id = s.id
	WHERE s.cat != 'done' OR s.recent <= ?
	ORDER BY s.pos, i.column_id, i.rank`
	return r.issues(ctx, q, append(args, limit)...)
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// The cards of a column (bind: the column) are found through the board index, which starts with the project.
const (
	inColumnSQL    = "FROM tracker_issues WHERE project_id = (SELECT project_id FROM tracker_columns WHERE id = ?1) AND column_id = ?1"
	columnRanksSQL = "SELECT rank " + inColumnSQL + " ORDER BY rank"
	lastRankSQL    = "SELECT rank " + inColumnSQL + " AND id != ?2 ORDER BY rank DESC LIMIT 1"
)

// LastRank is the rank of a column's last card other than exceptID ("" = no such card).
func (r *Repository) LastRank(ctx context.Context, columnID, exceptID string) (domain.Rank, error) {
	var s string
	err := r.conn(ctx).QueryRowContext(ctx, lastRankSQL, columnID, exceptID).Scan(&s)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("reading the last rank: %w", err)
	}
	return domain.Rank(s), nil
}

// ColumnRanks lists a column's ranks in order.
func (r *Repository) ColumnRanks(ctx context.Context, columnID string) ([]domain.Rank, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, columnRanksSQL, columnID)
	if err != nil {
		return nil, fmt.Errorf("listing ranks: %w", err)
	}
	defer rows.Close()
	var out []domain.Rank
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, domain.Rank(s))
	}
	return out, rows.Err()
}

// Respread rewrites a column's ranks evenly in their current order. It does not change the cards' versions: the
// order a client sees stays the same.
func (r *Repository) Respread(ctx context.Context, columnID string) error {
	ids, err := r.columnIDs(ctx, columnID)
	if err != nil {
		return fmt.Errorf("respreading ranks: %w", err)
	}
	for n, rank := range domain.SpreadRanks(len(ids)) {
		if _, err := r.conn(ctx).ExecContext(ctx, "UPDATE tracker_issues SET rank = ? WHERE id = ?", string(rank), ids[n]); err != nil {
			return fmt.Errorf("respreading ranks: %w", err)
		}
	}
	return nil
}

// columnIDs lists a column's cards in rank order.
func (r *Repository) columnIDs(ctx context.Context, columnID string) ([]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT id "+inColumnSQL+" ORDER BY rank, id", columnID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ---- labels

// Labels lists a project's labels by name.
func (r *Repository) Labels(ctx context.Context, projectID string) ([]domain.Label, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT id, project_id, name, color FROM tracker_labels WHERE project_id = ? ORDER BY name, id", projectID)
	if err != nil {
		return nil, fmt.Errorf("listing labels: %w", err)
	}
	defer rows.Close()
	var out []domain.Label
	for rows.Next() {
		var l domain.Label
		if err := rows.Scan(&l.ID, &l.ProjectID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SaveLabel creates or renames a label; a name taken in the project is domain.ErrConflict.
func (r *Repository) SaveLabel(ctx context.Context, l domain.Label) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_labels(id, project_id, name, color, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, color = excluded.color WHERE tracker_labels.project_id = excluded.project_id`,
		l.ID, l.ProjectID, l.Name, l.Color, ts(time.Now()))
	if db.IsUniqueViolation(err) {
		return domain.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("saving label: %w", err)
	}
	return nil
}

// LabelIssues lists the cards that carry a label.
func (r *Repository) LabelIssues(ctx context.Context, labelID string) ([]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT issue_id FROM tracker_issue_labels WHERE label_id = ? ORDER BY issue_id", labelID)
	if err != nil {
		return nil, fmt.Errorf("listing labelled cards: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteLabel removes a label (and from its cards, by cascade).
func (r *Repository) DeleteLabel(ctx context.Context, projectID, id string) error {
	res, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM tracker_labels WHERE project_id = ? AND id = ?", projectID, id)
	if err != nil {
		return fmt.Errorf("deleting label: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ---- links

// Links lists the links of a card in either direction.
func (r *Repository) Links(ctx context.Context, issueID string) ([]domain.Link, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT from_issue, to_issue, kind, created_by, created_at FROM tracker_links WHERE from_issue = ?
		UNION ALL SELECT from_issue, to_issue, kind, created_by, created_at FROM tracker_links WHERE to_issue = ?`, issueID, issueID)
	if err != nil {
		return nil, fmt.Errorf("listing links: %w", err)
	}
	defer rows.Close()
	var out []domain.Link
	for rows.Next() {
		var l domain.Link
		var kind, created string
		if err := rows.Scan(&l.From, &l.To, &kind, &l.CreatedBy, &created); err != nil {
			return nil, err
		}
		l.Kind, l.CreatedAt = domain.LinkKind(kind), parseTS(created)
		out = append(out, l)
	}
	return out, rows.Err()
}

// AddLink stores a link; an existing one is domain.ErrLinkExists.
func (r *Repository) AddLink(ctx context.Context, l domain.Link) error {
	_, err := r.conn(ctx).ExecContext(ctx, "INSERT INTO tracker_links(from_issue, to_issue, kind, created_by, created_at) VALUES (?, ?, ?, ?, ?)",
		l.From, l.To, string(l.Kind), l.CreatedBy, ts(l.CreatedAt))
	if db.IsUniqueViolation(err) {
		return domain.ErrLinkExists
	}
	if err != nil {
		return fmt.Errorf("adding link: %w", err)
	}
	return nil
}

// RemoveLink deletes a link; a missing one is domain.ErrNotFound.
func (r *Repository) RemoveLink(ctx context.Context, l domain.Link) error {
	res, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM tracker_links WHERE from_issue = ? AND to_issue = ? AND kind = ?",
		l.From, l.To, string(l.Kind))
	if err != nil {
		return fmt.Errorf("removing link: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// BlocksGraph lists a project's blocks links as card -> cards it blocks.
func (r *Repository) BlocksGraph(ctx context.Context, projectID string) (map[string][]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT k.from_issue, k.to_issue FROM tracker_links k
		JOIN tracker_issues i ON i.id = k.from_issue WHERE i.project_id = ? AND k.kind = 'blocks'`, projectID)
	if err != nil {
		return nil, fmt.Errorf("loading blocks links: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var from, to string
		if err := rows.Scan(&from, &to); err != nil {
			return nil, err
		}
		out[from] = append(out[from], to)
	}
	return out, rows.Err()
}

// Parents lists a project's parent links as subtask -> parent.
func (r *Repository) Parents(ctx context.Context, projectID string) (map[string]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT k.to_issue, k.from_issue FROM tracker_links k
		JOIN tracker_issues i ON i.id = k.from_issue WHERE i.project_id = ? AND k.kind = 'parent'`, projectID)
	if err != nil {
		return nil, fmt.Errorf("loading parent links: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, err
		}
		out[child] = parent
	}
	return out, rows.Err()
}

// LinkEnds implements app.Repository (KIN-688): one query whatever the number of cards.
func (r *Repository) LinkEnds(ctx context.Context, issueIDs []string) ([]domain.LinkEnd, error) {
	ids, err := json.Marshal(append([]string{}, issueIDs...))
	if err != nil {
		return nil, fmt.Errorf("loading card relations: %w", err)
	}
	rows, err := r.conn(ctx).QueryContext(ctx, `WITH wanted(id) AS (SELECT value FROM json_each(?1)),
		ends(self, other, kind) AS (
			SELECT from_issue, to_issue, kind FROM tracker_links WHERE kind IN ('blocks', 'parent') AND from_issue IN (SELECT id FROM wanted)
			UNION ALL SELECT to_issue, from_issue, CASE kind WHEN 'blocks' THEN 'blocked_by' ELSE 'subtask' END
				FROM tracker_links WHERE kind IN ('blocks', 'parent') AND to_issue IN (SELECT id FROM wanted))
		SELECT e.self, e.kind, sc.category = 'done', oc.category = 'done' FROM ends e
		JOIN tracker_issues s ON s.id = e.self JOIN tracker_columns sc ON sc.id = s.column_id
		JOIN tracker_issues o ON o.id = e.other JOIN tracker_columns oc ON oc.id = o.column_id`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("loading card relations: %w", err)
	}
	defer rows.Close()
	var out []domain.LinkEnd
	for rows.Next() {
		var e domain.LinkEnd
		if err := rows.Scan(&e.Issue, &e.Kind, &e.SelfDone, &e.OtherDone); err != nil {
			return nil, fmt.Errorf("loading card relations: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// OpenBlockers maps the cards onto the cards that block them and are not in a done column.
func (r *Repository) OpenBlockers(ctx context.Context, issueIDs []string) (map[string][]string, error) {
	out := map[string][]string{}
	err := chunks(issueIDs, func(part []string) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT k.to_issue, k.from_issue FROM tracker_links k
			JOIN tracker_issues b ON b.id = k.from_issue JOIN tracker_columns bc ON bc.id = b.column_id
			WHERE k.kind = 'blocks' AND bc.category != 'done' AND k.to_issue IN (`+placeholders(len(part))+`)
			ORDER BY b.number`, anys(part)...)
		if err != nil {
			return fmt.Errorf("loading blockers: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var to, from string
			if err := rows.Scan(&to, &from); err != nil {
				return err
			}
			out[to] = append(out[to], from)
		}
		return rows.Err()
	})
	return out, err
}

// ---- comments

const commentCols = "id, issue_id, author_kind, author_id, COALESCE(task_id, ''), body, created_at, edited_at, deleted_at"

func scanComment(s scanner) (domain.Comment, error) {
	var c domain.Comment
	var kind, created string
	var edited, deleted sql.NullString
	if err := s.Scan(&c.ID, &c.IssueID, &kind, &c.AuthorID, &c.TaskID, &c.Body, &created, &edited, &deleted); err != nil {
		return domain.Comment{}, err
	}
	c.AuthorKind, c.CreatedAt = domain.AuthorKind(kind), parseTS(created)
	if edited.Valid {
		t := parseTS(edited.String)
		c.EditedAt = &t
	}
	if deleted.Valid {
		t := parseTS(deleted.String)
		c.DeletedAt = &t
	}
	return c, nil
}

func (r *Repository) comments(ctx context.Context, q string, args ...any) ([]domain.Comment, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing comments: %w", err)
	}
	defer rows.Close()
	var out []domain.Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RecentHumanComments lists the newest limit live comments people wrote, here or in YouTrack (domain.Comment.Imported),
// oldest first. A card's other comments are not read.
func (r *Repository) RecentHumanComments(ctx context.Context, issueID string, limit int) ([]domain.Comment, error) {
	out, err := r.comments(ctx, "SELECT "+commentCols+` FROM tracker_comments WHERE issue_id = ? AND deleted_at IS NULL
		AND (author_kind = ? OR author_kind = ? AND author_id = ?) ORDER BY created_at DESC, rowid DESC LIMIT ?`,
		issueID, string(domain.AuthorUser), string(domain.AuthorSystem), domain.ImportAuthorID, limit)
	slices.Reverse(out)
	return out, err
}

// CardStamp reads what the agent would read of a card (KIN-385): its version, its comments and files by id with their
// latest change (an edit, a deletion, a purge), and its links with the linked card's version (its title and column), in
// a stable order.
func (r *Repository) CardStamp(ctx context.Context, issueID string) (domain.CardStamp, error) {
	var s domain.CardStamp
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT version,
		(SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT id || ':' || COALESCE(edited_at, '') || ':' ||
			COALESCE(deleted_at, '') AS x FROM tracker_comments WHERE issue_id = ?1 ORDER BY id)),
		(SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT id || ':' || COALESCE(comment_id, '') || ':' ||
			COALESCE(purged_at, '') AS x FROM tracker_attachments WHERE issue_id = ?1 ORDER BY id)),
		(SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT l.kind || ':' || l.from_issue || ':' || l.to_issue || ':' ||
			o.version AS x FROM tracker_links l JOIN tracker_issues o ON o.id = CASE WHEN l.from_issue = ?1 THEN l.to_issue
			ELSE l.from_issue END WHERE l.from_issue = ?1 OR l.to_issue = ?1 ORDER BY l.from_issue, l.to_issue, l.kind))
		FROM tracker_issues WHERE id = ?1`, issueID).Scan(&s.Version, &s.Comments, &s.Files, &s.Links)
	if errors.Is(err, sql.ErrNoRows) {
		return s, domain.ErrNotFound
	}
	if err != nil {
		return s, fmt.Errorf("reading the card's stamp: %w", err)
	}
	return s, nil
}

// CountComments counts a card's comments, deleted ones too.
func (r *Repository) CountComments(ctx context.Context, issueID string) (int, error) {
	var n int
	if err := r.conn(ctx).QueryRowContext(ctx, "SELECT count(*) FROM tracker_comments WHERE issue_id = ?", issueID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting comments: %w", err)
	}
	return n, nil
}

// CommentsPage lists a page of a card's comments oldest first.
func (r *Repository) CommentsPage(ctx context.Context, issueID string, offset, limit int) ([]domain.Comment, error) {
	return r.comments(ctx, "SELECT "+commentCols+" FROM tracker_comments WHERE issue_id = ? ORDER BY created_at, rowid LIMIT ? OFFSET ?",
		issueID, limit, offset)
}

// Comment loads a comment.
func (r *Repository) Comment(ctx context.Context, id string) (domain.Comment, error) {
	c, err := scanComment(r.conn(ctx).QueryRowContext(ctx, "SELECT "+commentCols+" FROM tracker_comments WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Comment{}, domain.ErrNotFound
	}
	return c, err
}

// SaveComment inserts or updates a comment; a deleted comment loses its body.
func (r *Repository) SaveComment(ctx context.Context, c domain.Comment) error {
	body := c.Body
	if c.DeletedAt != nil {
		body = "-" // the schema requires a body; the deleted text is not kept
	}
	var task any
	if c.TaskID != "" {
		task = c.TaskID
	}
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_comments(id, issue_id, author_kind, author_id, task_id, body, created_at,
		edited_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET body = excluded.body, edited_at = excluded.edited_at, deleted_at = excluded.deleted_at`,
		c.ID, c.IssueID, string(c.AuthorKind), c.AuthorID, task, body, ts(c.CreatedAt), nullTS(c.EditedAt), nullTS(c.DeletedAt))
	if err != nil {
		return fmt.Errorf("saving comment: %w", err)
	}
	return nil
}

// ---- history

// AppendEvents appends to the cards' history feeds.
func (r *Repository) AppendEvents(ctx context.Context, events []domain.IssueEvent) error {
	for _, e := range events {
		if _, err := r.conn(ctx).ExecContext(ctx, "INSERT INTO tracker_issue_events(issue_id, at, actor, field, old, new) VALUES (?, ?, ?, ?, ?, ?)",
			e.IssueID, ts(e.At), e.Actor, e.Field, e.Old, e.New); err != nil {
			return fmt.Errorf("appending card history: %w", err)
		}
	}
	return nil
}

// Events returns a card's newest limit events, oldest first.
func (r *Repository) Events(ctx context.Context, issueID string, limit int) ([]domain.IssueEvent, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT issue_id, at, actor, field, old, new FROM (
		SELECT * FROM tracker_issue_events WHERE issue_id = ? ORDER BY id DESC LIMIT ?) ORDER BY id`, issueID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing card history: %w", err)
	}
	defer rows.Close()
	var out []domain.IssueEvent
	for rows.Next() {
		var e domain.IssueEvent
		var at string
		if err := rows.Scan(&e.IssueID, &at, &e.Actor, &e.Field, &e.Old, &e.New); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// IssueRuns lists the workflow tasks the agent ran for a card, newest start first: the run events, and the tasks of
// agent comments for runs older than those events (KIN-246). Actor is the one of the first start (SQLite takes a
// bare column from the min() row).
func (r *Repository) IssueRuns(ctx context.Context, issueID string, limit int) ([]domain.IssueRun, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT task, min(at), actor FROM (
		SELECT new AS task, at, actor FROM tracker_issue_events WHERE issue_id = ? AND field = ? AND new != ''
		UNION ALL
		SELECT task_id, created_at, '' FROM tracker_comments
			WHERE issue_id = ? AND author_kind = 'agent' AND coalesce(task_id, '') != '')
		GROUP BY task ORDER BY min(at) DESC, task LIMIT ?`, issueID, domain.EventRun, issueID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing card runs: %w", err)
	}
	defer rows.Close()
	var out []domain.IssueRun
	for rows.Next() {
		var run domain.IssueRun
		var at string
		if err := rows.Scan(&run.TaskID, &at, &run.Actor); err != nil {
			return nil, err
		}
		run.At = parseTS(at)
		out = append(out, run)
	}
	return out, rows.Err()
}
