package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-701: the reports of projects and what their runs saved so far.

var _ app.ReportRepository = (*Repository)(nil)

const reportCols = `id, project_id, created_by, request_key, title, brief, state, error, reason, runner_id, agent, model, refused, fence,
	usage_json, created_at, queued_at, updated_at, started_at, deadline_at, ended_at, version, parts_json`

// CreateReport inserts the report at version 1; domain.ErrConflict for a request key the project has already.
func (r *Repository) CreateReport(ctx context.Context, p *domain.Report) error {
	usage, err := json.Marshal(p.Usage)
	if err != nil {
		return fmt.Errorf("encoding the report usage: %w", err)
	}
	parts, err := encodeParts(p.Parts)
	if err != nil {
		return err
	}
	p.Version = 1
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO project_reports(`+reportCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, p.ProjectID, p.CreatedBy, nullStr(p.RequestKey),
		p.Title, p.Brief, p.State, p.Error, p.Reason, p.RunnerID, p.Agent, p.Model, p.Refused, p.Fence, string(usage), ts(p.CreatedAt),
		ts(p.QueuedAt), ts(p.UpdatedAt), nullTS(p.StartedAt), nullTS(p.DeadlineAt), nullTS(p.EndedAt), p.Version, parts)
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("project %s: %w", p.ProjectID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating report: %w", err)
	}
	return nil
}

func encodeParts(parts []domain.ReportPart) (string, error) {
	if len(parts) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return "", fmt.Errorf("encoding the report parts: %w", err)
	}
	return string(b), nil
}

func scanReport(s scanner) (domain.Report, error) {
	var p domain.Report
	var key, started, deadline, ended sql.NullString
	var usage, created, queued, updated, parts string
	err := s.Scan(&p.ID, &p.ProjectID, &p.CreatedBy, &key, &p.Title, &p.Brief, &p.State, &p.Error, &p.Reason, &p.RunnerID, &p.Agent,
		&p.Model, &p.Refused, &p.Fence, &usage, &created, &queued, &updated, &started, &deadline, &ended, &p.Version, &parts)
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.ErrNotFound
	}
	if err != nil {
		return p, fmt.Errorf("reading report: %w", err)
	}
	p.RequestKey = key.String
	if err := json.Unmarshal([]byte(usage), &p.Usage); err != nil {
		return p, fmt.Errorf("reading report %s usage: %w", p.ID, err)
	}
	if err := json.Unmarshal([]byte(parts), &p.Parts); err != nil {
		return p, fmt.Errorf("reading report %s parts: %w", p.ID, err)
	}
	if len(p.Parts) == 0 {
		p.Parts = nil
	}
	if p.CreatedAt, err = parseTS(created); err == nil {
		p.QueuedAt, err = parseTS(queued)
	}
	if err == nil {
		p.UpdatedAt, err = parseTS(updated)
	}
	if err == nil {
		p.StartedAt, err = parseNullTS(started)
	}
	if err == nil {
		p.DeadlineAt, err = parseNullTS(deadline)
	}
	if err == nil {
		p.EndedAt, err = parseNullTS(ended)
	}
	if err != nil {
		return p, fmt.Errorf("reading report %s: %w", p.ID, err)
	}
	return p, nil
}

// Report returns a report; domain.ErrNotFound.
func (r *Repository) Report(ctx context.Context, id string) (domain.Report, error) {
	return scanReport(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+reportCols+` FROM project_reports WHERE id = ?`, id))
}

// ReportByRequestKey returns the project's report made with the request key; domain.ErrNotFound.
func (r *Repository) ReportByRequestKey(ctx context.Context, projectID, key string) (domain.Report, error) {
	return scanReport(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+reportCols+` FROM project_reports
		WHERE project_id = ? AND request_key = ?`, projectID, key))
}

// SaveReport stores the changed report under its version; domain.ErrConflict when it changed since it was read.
func (r *Repository) SaveReport(ctx context.Context, p *domain.Report) error {
	usage, err := json.Marshal(p.Usage)
	if err != nil {
		return fmt.Errorf("encoding the report usage: %w", err)
	}
	parts, err := encodeParts(p.Parts)
	if err != nil {
		return err
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE project_reports SET state = ?, error = ?, reason = ?, runner_id = ?,
		agent = ?, model = ?, refused = ?, fence = ?, usage_json = ?, queued_at = ?, updated_at = ?, started_at = ?, deadline_at = ?, ended_at = ?,
		parts_json = ?, version = version + 1 WHERE id = ? AND version = ?`, p.State, p.Error, p.Reason, p.RunnerID, p.Agent, p.Model, p.Refused, p.Fence,
		string(usage), ts(p.QueuedAt), ts(p.UpdatedAt), nullTS(p.StartedAt), nullTS(p.DeadlineAt), nullTS(p.EndedAt), parts, p.ID, p.Version)
	if err := oneRow(res, err, "saving report"); err != nil {
		return err
	}
	p.Version++
	return nil
}

func (r *Repository) reports(ctx context.Context, where string, args ...any) ([]domain.Report, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+reportCols+` FROM project_reports WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("listing reports: %w", err)
	}
	defer rows.Close()
	var out []domain.Report
	for rows.Next() {
		p, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProjectReports returns the project's newest limit reports, newest first.
func (r *Repository) ProjectReports(ctx context.Context, projectID string, limit int) ([]domain.Report, error) {
	return r.reports(ctx, `project_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, projectID, limit)
}

// ActiveReports returns at most limit queued or running reports, the longest waiting first (project_reports_active).
func (r *Repository) ActiveReports(ctx context.Context, limit int) ([]domain.Report, error) {
	return r.reports(ctx, `state IN ('queued', 'running') ORDER BY queued_at, id LIMIT ?`, limit)
}

// RunningReports counts the running reports per runner.
func (r *Repository) RunningReports(ctx context.Context) (map[string]int, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT runner_id, COUNT(*) FROM project_reports
		WHERE state IN ('queued', 'running') AND state = 'running' GROUP BY runner_id`)
	if err != nil {
		return nil, fmt.Errorf("counting running reports: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("counting running reports: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ReportDocuments returns what the report's runs saved so far, by repository and name.
func (r *Repository) ReportDocuments(ctx context.Context, reportID string) ([]domain.ReportDocument, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT repository, name, content FROM project_report_documents
		WHERE report_id = ? ORDER BY repository, name`,
		reportID)
	if err != nil {
		return nil, fmt.Errorf("listing report documents: %w", err)
	}
	defer rows.Close()
	var out []domain.ReportDocument
	for rows.Next() {
		var d domain.ReportDocument
		if err := rows.Scan(&d.Repository, &d.Name, &d.Content); err != nil {
			return nil, fmt.Errorf("reading report document: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PutReportDocument stores the document under its repository and name.
func (r *Repository) PutReportDocument(ctx context.Context, reportID string, d domain.ReportDocument) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO project_report_documents(report_id, repository, name, content)
		VALUES (?, ?, ?, ?) ON CONFLICT(report_id, repository, name) DO UPDATE SET content = excluded.content`, reportID, d.Repository, d.Name, d.Content)
	if err != nil {
		return fmt.Errorf("saving report document: %w", err)
	}
	return nil
}

// DeleteReportDocuments drops what the report's runs saved.
func (r *Repository) DeleteReportDocuments(ctx context.Context, reportID string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM project_report_documents WHERE report_id = ?`, reportID); err != nil {
		return fmt.Errorf("deleting report documents: %w", err)
	}
	return nil
}

// DeletePartDocuments drops what the report saved about one repository.
func (r *Repository) DeletePartDocuments(ctx context.Context, reportID, repository string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM project_report_documents WHERE report_id = ? AND repository = ?`,
		reportID, repository); err != nil {
		return fmt.Errorf("deleting the documents of a report's part: %w", err)
	}
	return nil
}
