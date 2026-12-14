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

// MemberStarts loads the project's setting (KIN-384); the zero value when nobody decided.
func (r *Repository) MemberStarts(ctx context.Context, projectID string) (domain.MemberStarts, error) {
	var enabled sql.NullBool
	var m domain.MemberStarts
	var at string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT enabled, COALESCE(set_by_id, ''), set_by, set_at, notice_dismissed
		FROM project_member_starts WHERE project_id = ?`, projectID).Scan(&enabled, &m.ByID, &m.By, &at, &m.NoticeDismissed)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.MemberStarts{}, nil
	}
	if err != nil {
		return domain.MemberStarts{}, fmt.Errorf("reading who may start agents: %w", err)
	}
	m.Decided, m.Enabled = enabled.Valid, enabled.Bool
	if at != "" {
		if m.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return domain.MemberStarts{}, fmt.Errorf("reading who may start agents: %w", err)
		}
	}
	return m, nil
}

// SaveMemberStarts replaces the project's setting.
func (r *Repository) SaveMemberStarts(ctx context.Context, projectID string, m domain.MemberStarts) error {
	at := ""
	if !m.At.IsZero() {
		at = ts(m.At)
	}
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO project_member_starts(project_id, enabled, set_by_id, set_by,
		set_at, notice_dismissed) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(project_id) DO UPDATE SET enabled = excluded.enabled,
		set_by_id = excluded.set_by_id, set_by = excluded.set_by, set_at = excluded.set_at,
		notice_dismissed = excluded.notice_dismissed`, projectID, sql.NullBool{Bool: m.Enabled, Valid: m.Decided},
		sql.NullString{String: m.ByID, Valid: m.ByID != ""}, m.By, at, m.NoticeDismissed)
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	return err
}

// UndecidedMemberStarts lists the projects the Owner's notice is about.
func (r *Repository) UndecidedMemberStarts(ctx context.Context) ([]domain.Project, error) {
	return r.list(ctx, `SELECT p.id, p.slug, p.name, p.created_at FROM projects p
		LEFT JOIN project_member_starts s ON s.project_id = p.id
		WHERE s.enabled IS NULL AND COALESCE(s.notice_dismissed, 0) = 0
		  AND EXISTS (SELECT 1 FROM project_memberships m WHERE m.project_id = p.id AND m.role = 'member')
		ORDER BY p.name, p.id`)
}
