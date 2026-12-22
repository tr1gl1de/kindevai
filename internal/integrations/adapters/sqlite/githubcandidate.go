package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// GitHubCandidate loads the App that is being tested, waits for the Owner or was refused (KIN-613);
// domain.ErrNotConfigured when there is none.
func (r *Repository) GitHubCandidate(ctx context.Context) (domain.GitHubCandidate, error) {
	var c domain.GitHubCandidate
	var updated, status string
	var requested, checked, accepted, installations, access sql.NullString
	a := &c.App
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT app_id, slug, updated_at, check_status, check_id, check_code, check_detail,
		check_requested_at, checked_at, accepted_at, clear_webhook, installations, access FROM github_candidate WHERE id = 1`).Scan(
		&a.AppID, &a.Slug, &updated, &status, &a.Check.ID, &a.Check.Code, &a.Check.Detail, &requested, &checked, &accepted,
		&c.ClearWebhook, &installations, &access)
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.ErrNotConfigured
	}
	if err != nil {
		return c, fmt.Errorf("reading github candidate: %w", err)
	}
	a.Check.Status = domain.CheckStatus(status)
	var errs [6]error
	a.UpdatedAt, errs[0] = parseTS(updated)
	a.Check.RequestedAt, errs[1] = parseNullTS(requested)
	a.Check.CheckedAt, errs[2] = parseNullTS(checked)
	c.AcceptedAt, errs[3] = parseNullTS(accepted)
	if installations.Valid {
		errs[4] = json.Unmarshal([]byte(installations.String), &a.Installations)
	}
	if access.Valid {
		errs[5] = json.Unmarshal([]byte(access.String), &c.Access)
	}
	if err := errors.Join(errs[:]...); err != nil {
		return c, fmt.Errorf("reading github candidate: %w", err)
	}
	return c, nil
}

// SaveGitHubCandidate inserts or replaces it.
func (r *Repository) SaveGitHubCandidate(ctx context.Context, c domain.GitHubCandidate) error {
	a := c.App
	installations, err := nullJSON(a.Installations)
	if err != nil {
		return fmt.Errorf("encoding installations: %w", err)
	}
	access, err := nullJSON(c.Access)
	if err != nil {
		return fmt.Errorf("encoding repository access: %w", err)
	}
	if _, err := r.conn(ctx).ExecContext(ctx, `INSERT OR REPLACE INTO github_candidate(id, app_id, slug, updated_at, check_status,
		check_id, check_code, check_detail, check_requested_at, checked_at, accepted_at, clear_webhook, installations, access)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.AppID, a.Slug, ts(a.UpdatedAt), string(a.Check.Status), a.Check.ID, a.Check.Code, a.Check.Detail,
		nullTS(a.Check.RequestedAt), nullTS(a.Check.CheckedAt), nullTS(c.AcceptedAt), c.ClearWebhook, installations, access); err != nil {
		return fmt.Errorf("saving github candidate: %w", err)
	}
	return nil
}

// DeleteGitHubCandidate removes it (no error if there is none).
func (r *Repository) DeleteGitHubCandidate(ctx context.Context) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM github_candidate"); err != nil {
		return fmt.Errorf("deleting github candidate: %w", err)
	}
	return nil
}

// nullJSON is a list as JSON, NULL for nil.
func nullJSON[T any](list []T) (sql.NullString, error) {
	if list == nil {
		return sql.NullString{}, nil
	}
	b, err := json.Marshal(list)
	return sql.NullString{String: string(b), Valid: true}, err
}
