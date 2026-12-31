package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// SDKInstall loads the project's setting; the zero value (allowed) when the Owner never chose.
func (r *Repository) SDKInstall(ctx context.Context, projectID string) (domain.SDKInstall, error) {
	m := domain.SDKInstall{Decided: true}
	var at string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT enabled, COALESCE(set_by_id, ''), set_by, set_at
		FROM project_sdk_install WHERE project_id = ?`, projectID).Scan(&m.Enabled, &m.ByID, &m.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SDKInstall{}, nil
	}
	if err != nil {
		return domain.SDKInstall{}, fmt.Errorf("reading the SDK install setting: %w", err)
	}
	if at != "" {
		if m.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return domain.SDKInstall{}, fmt.Errorf("reading the SDK install setting: %w", err)
		}
	}
	return m, nil
}

// SaveSDKInstall replaces the project's setting.
func (r *Repository) SaveSDKInstall(ctx context.Context, projectID string, m domain.SDKInstall) error {
	at := ""
	if !m.At.IsZero() {
		at = ts(m.At)
	}
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO project_sdk_install(project_id, enabled, set_by_id, set_by, set_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(project_id) DO UPDATE SET enabled = excluded.enabled,
		set_by_id = excluded.set_by_id, set_by = excluded.set_by, set_at = excluded.set_at`, projectID, m.Enabled,
		sql.NullString{String: m.ByID, Valid: m.ByID != ""}, m.By, at)
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	return err
}
