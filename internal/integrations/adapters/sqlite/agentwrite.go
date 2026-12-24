package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// This file implements app.AgentWriteStore (KIN-649).

func (r *Repository) agentWrite(ctx context.Context, column, value string) (domain.AgentWrite, error) {
	var w domain.AgentWrite
	var kind, status, created, updated string
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT key, write_key, kind, project_id, actor_id, actor_login, issue_id,
		status, reason, created_at, updated_at FROM tracker_agent_writes WHERE `+column+` = ?`, value).Scan(&w.Key, &w.WriteKey,
		&kind, &w.ProjectID, &w.ActorID, &w.ActorLogin, &w.IssueID, &status, &w.Reason, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return w, domain.ErrNotFound
	}
	if err != nil {
		return w, fmt.Errorf("reading an agent's write: %w", err)
	}
	w.Kind, w.Status = domain.AgentWriteKind(kind), domain.AgentWriteStatus(status)
	if w.CreatedAt, err = parseTS(created); err != nil {
		return w, err
	}
	w.UpdatedAt, err = parseTS(updated)
	return w, err
}

// AgentWrite finds a request by its key.
func (r *Repository) AgentWrite(ctx context.Context, key string) (domain.AgentWrite, error) {
	return r.agentWrite(ctx, "key", key)
}

// AgentWriteByWriteKey finds the request whose latest attempt has the outbox key.
func (r *Repository) AgentWriteByWriteKey(ctx context.Context, writeKey string) (domain.AgentWrite, error) {
	return r.agentWrite(ctx, "write_key", writeKey)
}

// SaveAgentWrite inserts the request or replaces it.
func (r *Repository) SaveAgentWrite(ctx context.Context, w domain.AgentWrite) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_agent_writes(key, write_key, kind, project_id, actor_id,
		actor_login, issue_id, status, reason, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET write_key = excluded.write_key, issue_id = excluded.issue_id, status = excluded.status,
		reason = excluded.reason, created_at = excluded.created_at, updated_at = excluded.updated_at`,
		w.Key, w.WriteKey, string(w.Kind), w.ProjectID, w.ActorID, w.ActorLogin, w.IssueID, string(w.Status), w.Reason,
		ts(w.CreatedAt), ts(w.UpdatedAt))
	if err != nil {
		return fmt.Errorf("saving an agent's write: %w", err)
	}
	return nil
}
