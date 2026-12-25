package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// MCPTokenRepository stores MCP tokens (KIN-644).
type MCPTokenRepository struct{ db *sql.DB }

// NewMCPTokenRepository returns a repository on d.
func NewMCPTokenRepository(d *sql.DB) *MCPTokenRepository { return &MCPTokenRepository{db: d} }

const mcpCols = `t.id, t.user_id, t.name, t.mode, t.all_projects, t.hash, t.hint, t.created_at, t.last_used_at, t.expires_at,
	(SELECT COALESCE(group_concat(project_id, char(10)), '') FROM mcp_token_projects p WHERE p.token_id = t.id)`

// Create inserts a token with its selected projects; call it in a transaction.
func (r *MCPTokenRepository) Create(ctx context.Context, t domain.MCPToken) error {
	var expires any
	if t.ExpiresAt != nil {
		expires = ts(*t.ExpiresAt)
	}
	q := db.Conn(ctx, r.db)
	if _, err := q.ExecContext(ctx, `INSERT INTO mcp_tokens(id, user_id, name, mode, all_projects, hash, hint, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.UserID, t.Name, string(t.Mode), t.AllProjects, t.Hash, t.Hint,
		ts(t.CreatedAt), expires); err != nil {
		return fmt.Errorf("creating MCP token: %w", err)
	}
	for _, id := range t.ProjectIDs {
		if _, err := q.ExecContext(ctx, "INSERT INTO mcp_token_projects(token_id, project_id) VALUES (?, ?)", t.ID, id); err != nil {
			return fmt.Errorf("creating MCP token: %w", err)
		}
	}
	return nil
}

// ByHash loads a token; domain.ErrNotFound if unknown.
func (r *MCPTokenRepository) ByHash(ctx context.Context, hash []byte) (domain.MCPToken, error) {
	return scanMCPToken(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+mcpCols+" FROM mcp_tokens t WHERE t.hash = ?", hash))
}

// ByUser lists a user's tokens, newest first.
func (r *MCPTokenRepository) ByUser(ctx context.Context, userID string) ([]domain.MCPToken, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx,
		"SELECT "+mcpCols+" FROM mcp_tokens t WHERE t.user_id = ? ORDER BY t.created_at DESC, t.id", userID)
	if err != nil {
		return nil, fmt.Errorf("listing MCP tokens: %w", err)
	}
	defer rows.Close()
	var out []domain.MCPToken
	for rows.Next() {
		t, err := scanMCPToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Touch records the last use.
func (r *MCPTokenRepository) Touch(ctx context.Context, id string, at time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, "UPDATE mcp_tokens SET last_used_at = ? WHERE id = ?", ts(at), id); err != nil {
		return fmt.Errorf("touching MCP token: %w", err)
	}
	return nil
}

// Delete removes one token of the user; domain.ErrNotFound if it has none with id.
func (r *MCPTokenRepository) Delete(ctx context.Context, userID, id string) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM mcp_tokens WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return fmt.Errorf("revoking MCP token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(domain.ErrNotFound, err)
	}
	return nil
}

// DeleteByUser removes all the user's tokens (disable, password reset, recovery).
func (r *MCPTokenRepository) DeleteByUser(ctx context.Context, userID string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM mcp_tokens WHERE user_id = ?", userID); err != nil {
		return fmt.Errorf("revoking MCP tokens: %w", err)
	}
	return nil
}

func scanMCPToken(row rowScanner) (domain.MCPToken, error) {
	var t domain.MCPToken
	var mode, created, projects string
	var used, expires sql.NullString
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &mode, &t.AllProjects, &t.Hash, &t.Hint, &created, &used, &expires, &projects)
	if errors.Is(err, sql.ErrNoRows) {
		return t, domain.ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("reading MCP token: %w", err)
	}
	t.Mode = domain.MCPMode(mode)
	if projects != "" {
		t.ProjectIDs = strings.Split(projects, "\n")
	}
	parse := func(s sql.NullString) (*time.Time, error) {
		if !s.Valid {
			return nil, nil
		}
		v, err := time.Parse(time.RFC3339Nano, s.String)
		return &v, err
	}
	if t.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err == nil {
		if t.LastUsedAt, err = parse(used); err == nil {
			t.ExpiresAt, err = parse(expires)
		}
	}
	if err != nil {
		return t, fmt.Errorf("reading MCP token: %w", err)
	}
	return t, nil
}
