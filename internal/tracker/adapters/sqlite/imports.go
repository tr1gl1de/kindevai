package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Imports of YouTrack issues (KIN-252, tables of migration 0068).

var _ app.ImportStore = (*Repository)(nil)

const importCols = `id, project_id, source_project, instance, requested_by, state, resume_state, step, scanned, truncated,
	state_columns, totals, error_code, created_at, updated_at, finished_at`

func (r *Repository) scanImport(row *sql.Row) (domain.Import, error) {
	var i domain.Import
	var state, resume, columns, totals, created, updated string
	var finished sql.NullString
	err := row.Scan(&i.ID, &i.ProjectID, &i.Source.Key, &i.Source.Instance, &i.RequestedBy, &state, &resume, &i.Step,
		&i.Scanned, &i.Truncated, &columns, &totals, &i.ErrorCode, &created, &updated, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Import{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Import{}, fmt.Errorf("reading import: %w", err)
	}
	i.State, i.Resume = domain.ImportState(state), domain.ImportState(resume)
	i.CreatedAt, i.UpdatedAt = parseTS(created), parseTS(updated)
	if finished.Valid {
		t := parseTS(finished.String)
		i.FinishedAt = &t
	}
	if err := errors.Join(json.Unmarshal([]byte(columns), &i.StateColumns), json.Unmarshal([]byte(totals), &i.Totals)); err != nil {
		return domain.Import{}, fmt.Errorf("reading import: %w", err)
	}
	return i, nil
}

// Import loads an import.
func (r *Repository) Import(ctx context.Context, id string) (domain.Import, error) {
	return r.scanImport(r.conn(ctx).QueryRowContext(ctx, "SELECT "+importCols+" FROM tracker_imports WHERE id = ?", id))
}

// ProjectImport loads a project's latest import.
func (r *Repository) ProjectImport(ctx context.Context, projectID string) (domain.Import, error) {
	return r.scanImport(r.conn(ctx).QueryRowContext(ctx, "SELECT "+importCols+" FROM tracker_imports WHERE project_id = ?", projectID))
}

// ReplaceImport stores a new import in place of the project's previous one (with its items).
func (r *Repository) ReplaceImport(ctx context.Context, i domain.Import) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM tracker_imports WHERE project_id = ?", i.ProjectID); err != nil {
		return fmt.Errorf("replacing import: %w", err)
	}
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_imports(id, project_id, source_project, instance, requested_by,
		state, step, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		i.ID, i.ProjectID, i.Source.Key, i.Source.Instance, i.RequestedBy, string(i.State), i.Step, ts(i.CreatedAt), ts(i.UpdatedAt))
	if err != nil {
		return fmt.Errorf("creating import: %w", err)
	}
	return nil
}

// SaveImport updates the import's progress.
func (r *Repository) SaveImport(ctx context.Context, i domain.Import) error {
	columns, err := json.Marshal(i.StateColumns)
	if err != nil {
		return err
	}
	totals, err := json.Marshal(i.Totals)
	if err != nil {
		return err
	}
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_imports SET requested_by = ?, state = ?, resume_state = ?,
		step = ?, scanned = ?, truncated = ?, state_columns = ?, totals = ?, error_code = ?, updated_at = ?, finished_at = ?
		WHERE id = ?`, i.RequestedBy, string(i.State), string(i.Resume), i.Step, i.Scanned, i.Truncated, string(columns),
		string(totals), i.ErrorCode, ts(i.UpdatedAt), nullTS(i.FinishedAt), i.ID); err != nil {
		return fmt.Errorf("saving import: %w", err)
	}
	return nil
}

// AddImportItems adds the issues a preview page found; one already listed (the pages moved) is left as it is.
// added counts the new ones.
func (r *Repository) AddImportItems(ctx context.Context, items []domain.ImportItem) (added int, err error) {
	for _, it := range items {
		res, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_import_items(import_id, position, external_id, external_key,
			state_name, attachments, status, reason) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			it.ImportID, it.Position, it.ExternalID, it.ExternalKey, it.StateName, it.Attachments, string(it.Status),
			it.Reason)
		if err != nil {
			return 0, fmt.Errorf("saving import items: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(n)
	}
	return added, nil
}

// SaveImportItem updates what became of an issue.
func (r *Repository) SaveImportItem(ctx context.Context, it domain.ImportItem) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_import_items SET position = ?, state_name = ?, attachments = ?,
		status = ?, reason = ?, failures = ? WHERE import_id = ? AND external_id = ?`, it.Position, it.StateName, it.Attachments,
		string(it.Status), it.Reason, it.Failures, it.ImportID, it.ExternalID); err != nil {
		return fmt.Errorf("saving import item: %w", err)
	}
	return nil
}

func (r *Repository) importItems(ctx context.Context, where string, args ...any) ([]domain.ImportItem, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT import_id, position, external_id, external_key, state_name, attachments,
		status, reason, failures FROM tracker_import_items WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("listing import items: %w", err)
	}
	defer rows.Close()
	var out []domain.ImportItem
	for rows.Next() {
		var it domain.ImportItem
		var status string
		if err := rows.Scan(&it.ImportID, &it.Position, &it.ExternalID, &it.ExternalKey, &it.StateName, &it.Attachments,
			&status, &it.Reason, &it.Failures); err != nil {
			return nil, fmt.Errorf("listing import items: %w", err)
		}
		it.Status = domain.ImportItemStatus(status)
		out = append(out, it)
	}
	return out, rows.Err()
}

// PendingImportItems lists the next issues to import.
func (r *Repository) PendingImportItems(ctx context.Context, importID string, limit int) ([]domain.ImportItem, error) {
	return r.importItems(ctx, "import_id = ? AND status = 'pending' ORDER BY position LIMIT ?", importID, limit)
}

// LastImportPosition is the highest position of an import's issues.
func (r *Repository) LastImportPosition(ctx context.Context, importID string) (int, error) {
	var n int
	err := r.conn(ctx).QueryRowContext(ctx, "SELECT COALESCE(max(position), 0) FROM tracker_import_items WHERE import_id = ?", importID).Scan(&n)
	return n, err
}

// UnlinkedSources lists imported cards whose links were not added yet, also those of a cancelled import.
func (r *Repository) UnlinkedSources(ctx context.Context, projectID, instance string, limit int) ([]domain.IssueSource, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT external_id, external_key, issue_id, links FROM tracker_issue_sources
		WHERE project_id = ? AND instance = ? AND linked = 0 AND issue_id IS NOT NULL ORDER BY rowid LIMIT ?`, projectID, instance, limit)
	if err != nil {
		return nil, fmt.Errorf("listing unlinked cards: %w", err)
	}
	defer rows.Close()
	var out []domain.IssueSource
	for rows.Next() {
		s := domain.IssueSource{ProjectID: projectID, Instance: instance}
		var links string
		if err := rows.Scan(&s.ExternalID, &s.ExternalKey, &s.IssueID, &links); err != nil {
			return nil, fmt.Errorf("listing unlinked cards: %w", err)
		}
		if err := json.Unmarshal([]byte(links), &s.Links); err != nil {
			return nil, fmt.Errorf("listing unlinked cards: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SourceLinked records that the links of an imported card were added; they are not kept.
func (r *Repository) SourceLinked(ctx context.Context, s domain.IssueSource) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_issue_sources SET linked = 1, links = '[]'
		WHERE project_id = ? AND instance = ? AND external_id = ?`, s.ProjectID, s.Instance, s.ExternalID); err != nil {
		return fmt.Errorf("saving issue source: %w", err)
	}
	return nil
}

// SkippedImportItems lists the issues that are not imported, in source order.
func (r *Repository) SkippedImportItems(ctx context.Context, importID string, limit int) ([]domain.ImportItem, error) {
	return r.importItems(ctx, "import_id = ? AND status = 'skipped' ORDER BY position LIMIT ?", importID, limit)
}

// ImportCounts counts an import's issues by status, and those to import (pending or imported) by state with their
// attachments.
func (r *Repository) ImportCounts(ctx context.Context, importID string) (app.ImportCounts, error) {
	out := app.ImportCounts{Status: map[domain.ImportItemStatus]int{}, States: map[string]int{}}
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT status, state_name, count(*), COALESCE(sum(attachments), 0)
		FROM tracker_import_items WHERE import_id = ? GROUP BY status, state_name`, importID)
	if err != nil {
		return out, fmt.Errorf("counting import items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status, state string
		var n, files int
		if err := rows.Scan(&status, &state, &n, &files); err != nil {
			return out, fmt.Errorf("counting import items: %w", err)
		}
		s := domain.ImportItemStatus(status)
		out.Status[s] += n
		if s == domain.ItemPending || s == domain.ItemImported {
			out.States[state] += n
			out.Attachments += files
		}
	}
	return out, rows.Err()
}

// IssueSources finds the imported issues among the external ids, by external id.
func (r *Repository) IssueSources(ctx context.Context, projectID, instance string, externalIDs []string) (map[string]domain.IssueSource, error) {
	out := map[string]domain.IssueSource{}
	err := chunks(externalIDs, func(part []string) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT external_id, external_key, COALESCE(issue_id, ''), imported_at
			FROM tracker_issue_sources WHERE project_id = ? AND instance = ? AND external_id IN (`+placeholders(len(part))+`)`,
			append([]any{projectID, instance}, anys(part)...)...)
		if err != nil {
			return fmt.Errorf("listing issue sources: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			s := domain.IssueSource{ProjectID: projectID, Instance: instance}
			var at string
			if err := rows.Scan(&s.ExternalID, &s.ExternalKey, &s.IssueID, &at); err != nil {
				return fmt.Errorf("listing issue sources: %w", err)
			}
			s.ImportedAt = parseTS(at)
			out[s.ExternalID] = s
		}
		return rows.Err()
	})
	return out, err
}

// AddIssueSource records where a card came from; a source issue already imported is domain.ErrConflict.
func (r *Repository) AddIssueSource(ctx context.Context, s domain.IssueSource) error {
	links, err := json.Marshal(append([]domain.ImportLink{}, s.Links...))
	if err != nil {
		return err
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_issue_sources(project_id, instance, external_id, external_key,
		issue_id, imported_at, links, linked) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, s.ProjectID, s.Instance, s.ExternalID,
		s.ExternalKey, s.IssueID, ts(s.ImportedAt), string(links), s.Linked)
	if db.IsUniqueViolation(err) {
		return domain.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("saving issue source: %w", err)
	}
	return nil
}

// SourceOfIssue is where a card came from (domain.ErrNotFound for a card made on the board).
func (r *Repository) SourceOfIssue(ctx context.Context, issueID string) (domain.IssueSource, error) {
	s := domain.IssueSource{IssueID: issueID}
	var at string
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT project_id, instance, external_id, external_key, imported_at
		FROM tracker_issue_sources WHERE issue_id = ?`, issueID).Scan(&s.ProjectID, &s.Instance, &s.ExternalID, &s.ExternalKey, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.IssueSource{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.IssueSource{}, fmt.Errorf("reading issue source: %w", err)
	}
	s.ImportedAt = parseTS(at)
	return s, nil
}
