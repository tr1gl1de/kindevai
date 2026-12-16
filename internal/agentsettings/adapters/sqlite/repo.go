// Package sqlite stores the agent settings context (KIN-425): agent_settings_seen and agent_settings_approvals.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Repository implements app.Store.
type Repository struct{ db *sql.DB }

// New returns the repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func (r *Repository) conn(ctx context.Context) db.Executor { return db.Conn(ctx, r.db) }

type layer struct {
	Allow        []string `json:"allow,omitempty"`
	Deny         []string `json:"deny,omitempty"`
	Ask          []string `json:"ask,omitempty"`
	CodexSandbox string   `json:"codexSandbox,omitempty"`
	CodexNetwork *bool    `json:"codexNetwork,omitempty"`
}

type file struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type report struct {
	Files    []file   `json:"files,omitempty"`
	Repo     layer    `json:"repo"`
	Machine  layer    `json:"machine"`
	Dropped  []string `json:"dropped,omitempty"`
	Approved []string `json:"approved,omitempty"`
	More     int      `json:"more,omitempty"`
	Mode     string   `json:"mode,omitempty"`
}

func toLayer(l domain.Layer) layer   { return layer(l) }
func fromLayer(l layer) domain.Layer { return domain.Layer(l) }

// tsLayout sorts as text (fixed width, UTC).
const tsLayout = "2006-01-02T15:04:05.000000000Z07:00"

// SaveObservation replaces the newest observation of the project, repository and runner; a project that is gone is
// ignored (its attempts may still report).
func (r *Repository) SaveObservation(ctx context.Context, o domain.Observation) error {
	rep := report{Repo: toLayer(o.Repo), Machine: toLayer(o.Machine), Dropped: o.Dropped, Approved: o.Approved, More: o.More,
		Mode: o.Mode}
	for _, f := range o.Files {
		rep.Files = append(rep.Files, file(f))
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_settings_seen(project_id, repository, runner_id, report, seen_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(project_id, repository, runner_id) DO UPDATE SET report = excluded.report,
		seen_at = excluded.seen_at`, o.ProjectID, o.Repository, o.RunnerID, string(b), o.SeenAt.UTC().Format(tsLayout))
	if db.IsForeignKeyViolation(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("saving agent settings seen: %w", err)
	}
	return nil
}

// Observations returns the project's observations, newest first, at most limit.
func (r *Repository) Observations(ctx context.Context, projectID string, limit int) ([]domain.Observation, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT repository, runner_id, report, seen_at FROM agent_settings_seen
		WHERE project_id = ? ORDER BY seen_at DESC, repository, runner_id LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, fmt.Errorf("loading agent settings seen: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Observation
	for rows.Next() {
		o := domain.Observation{ProjectID: projectID}
		var raw, at string
		if err := rows.Scan(&o.Repository, &o.RunnerID, &raw, &at); err != nil {
			return nil, fmt.Errorf("loading agent settings seen: %w", err)
		}
		var rep report
		if err := json.Unmarshal([]byte(raw), &rep); err != nil {
			return nil, fmt.Errorf("decoding agent settings seen: %w", err)
		}
		if o.SeenAt, err = time.Parse(tsLayout, at); err != nil {
			return nil, fmt.Errorf("decoding agent settings seen: %w", err)
		}
		o.Repo, o.Machine, o.Dropped, o.Approved, o.More = fromLayer(rep.Repo), fromLayer(rep.Machine), rep.Dropped, rep.Approved, rep.More
		o.Mode = rep.Mode
		for _, f := range rep.Files {
			o.Files = append(o.Files, domain.File(f))
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Approvals returns the project's approvals, by repository and path.
func (r *Repository) Approvals(ctx context.Context, projectID string) ([]domain.Approval, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT repository, path, sha256, allow, COALESCE(approved_by_id, ''),
		approved_by, approved_at FROM agent_settings_approvals WHERE project_id = ? ORDER BY repository, path`, projectID)
	if err != nil {
		return nil, fmt.Errorf("loading agent settings approvals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Approval
	for rows.Next() {
		a := domain.Approval{ProjectID: projectID}
		var allow, at string
		if err := rows.Scan(&a.Repository, &a.Path, &a.SHA256, &allow, &a.ByID, &a.By, &at); err != nil {
			return nil, fmt.Errorf("loading agent settings approvals: %w", err)
		}
		if err := json.Unmarshal([]byte(allow), &a.Allow); err != nil {
			return nil, fmt.Errorf("decoding agent settings approval: %w", err)
		}
		if a.At, err = time.Parse(tsLayout, at); err != nil {
			return nil, fmt.Errorf("decoding agent settings approval: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveApproval replaces the approval of the project's repository file; domain.ErrNotFound for an unknown project.
func (r *Repository) SaveApproval(ctx context.Context, a domain.Approval) error {
	allow, err := json.Marshal(a.Allow)
	if err != nil {
		return err
	}
	var by any
	if a.ByID != "" {
		by = a.ByID
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_settings_approvals(project_id, repository, path, sha256, allow,
		approved_by_id, approved_by, approved_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(project_id, repository, path)
		DO UPDATE SET sha256 = excluded.sha256, allow = excluded.allow, approved_by_id = excluded.approved_by_id,
		approved_by = excluded.approved_by, approved_at = excluded.approved_at`,
		a.ProjectID, a.Repository, a.Path, a.SHA256, string(allow), by, a.By, a.At.UTC().Format(tsLayout))
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("saving agent settings approval: %w", err)
	}
	return nil
}

// DeleteApproval removes the approval of the project's repository file; false when there was none.
func (r *Repository) DeleteApproval(ctx context.Context, projectID, repository, path string) (bool, error) {
	res, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM agent_settings_approvals WHERE project_id = ? AND repository = ?
		AND path = ?`, projectID, repository, path)
	if err != nil {
		return false, fmt.Errorf("deleting agent settings approval: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
