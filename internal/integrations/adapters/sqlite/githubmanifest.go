package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// GitHubManifest loads the last manifest flow (KIN-280); domain.ErrNotFound when there is none.
func (r *Repository) GitHubManifest(ctx context.Context) (domain.GitHubManifest, error) {
	var m domain.GitHubManifest
	var status, created, expires string
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT flow_id, user_id, session_hash, state_hash, status, code, organization,
		administration, webhook, return_origin, replaces_app_id, created_at, expires_at, user_login FROM github_manifest WHERE id = 1`).Scan(
		&m.ID, &m.UserID, &m.SessionHash, &m.StateHash, &status, &m.Code, &m.Organization, &m.Administration, &m.Webhook,
		&m.ReturnOrigin, &m.ReplacesAppID, &created, &expires, &m.UserLogin)
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	if err == nil {
		m.Status = domain.ManifestStatus(status)
		if m.CreatedAt, err = parseTS(created); err == nil {
			m.ExpiresAt, err = parseTS(expires)
		}
	}
	if err != nil {
		return m, fmt.Errorf("reading github manifest: %w", err)
	}
	return m, nil
}

// SaveGitHubManifest inserts or replaces the manifest flow.
func (r *Repository) SaveGitHubManifest(ctx context.Context, m domain.GitHubManifest) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT OR REPLACE INTO github_manifest(id, flow_id, user_id, session_hash, state_hash,
		status, code, organization, administration, webhook, return_origin, replaces_app_id, created_at, expires_at, user_login)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ID, m.UserID, m.SessionHash, m.StateHash, string(m.Status), m.Code,
		m.Organization, m.Administration, m.Webhook, m.ReturnOrigin, m.ReplacesAppID, ts(m.CreatedAt), ts(m.ExpiresAt), m.UserLogin)
	if err != nil {
		return fmt.Errorf("saving github manifest: %w", err)
	}
	return nil
}

// DeleteGitHubManifest forgets the manifest flow.
func (r *Repository) DeleteGitHubManifest(ctx context.Context) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM github_manifest"); err != nil {
		return fmt.Errorf("deleting github manifest: %w", err)
	}
	return nil
}
