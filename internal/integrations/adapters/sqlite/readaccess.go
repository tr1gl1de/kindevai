package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// ReadAccess loads the project's switch (KIN-329); the zero value when it was never set.
func (r *Repository) ReadAccess(ctx context.Context, projectID string) (domain.ReadAccess, error) {
	var a domain.ReadAccess
	var at string
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT enabled, COALESCE(set_by_id, ''), set_by, set_at FROM project_read_access
		WHERE project_id = ?`, projectID).Scan(&a.Enabled, &a.ByID, &a.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReadAccess{}, nil
	}
	if err != nil {
		return domain.ReadAccess{}, fmt.Errorf("reading the project's read access: %w", err)
	}
	if a.At, err = parseTS(at); err != nil {
		return domain.ReadAccess{}, fmt.Errorf("reading the project's read access: %w", err)
	}
	return a, nil
}

// SaveReadAccess replaces the project's switch; domain.ErrNotFound for an unknown project.
func (r *Repository) SaveReadAccess(ctx context.Context, projectID string, a domain.ReadAccess) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO project_read_access(project_id, enabled, set_by_id, set_by, set_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(project_id) DO UPDATE SET enabled = excluded.enabled, set_by_id = excluded.set_by_id,
		set_by = excluded.set_by, set_at = excluded.set_at`, projectID, a.Enabled, nullStr(a.ByID), a.By, ts(a.At))
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("saving the project's read access: %w", err)
	}
	return nil
}
