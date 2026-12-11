package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Agent updates the Control Plane issued (KIN-259): one row per request, finished by the runner's consistent
// outcomes.

// agentUpdateRetention is how long a runner's requests are kept (dropped when it gets a new one).
const agentUpdateRetention = 90 * 24 * time.Hour

// RecordAgentUpdate stores an issued request and drops the runner's requests older than agentUpdateRetention.
func (r *Repository) RecordAgentUpdate(ctx context.Context, u domain.AgentUpdateRequest) error {
	conn := db.Conn(ctx, r.db)
	if _, err := conn.ExecContext(ctx, `DELETE FROM runner_agent_updates WHERE runner_id = ? AND requested_at < ?`,
		u.RunnerID, u.RequestedAt.Add(-agentUpdateRetention).UnixMilli()); err != nil {
		return fmt.Errorf("dropping old agent updates: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO runner_agent_updates(request_id, runner_id, from_version, to_version,
		requested_at) VALUES (?, ?, ?, ?, ?)`, u.RequestID, u.RunnerID, u.From, u.To, u.RequestedAt.UnixMilli()); err != nil {
		return fmt.Errorf("recording agent update: %w", err)
	}
	return nil
}

// AgentUpdateRequest returns request requestID of runnerID; nil when it was never issued to that runner.
func (r *Repository) AgentUpdateRequest(ctx context.Context, runnerID, requestID string) (*domain.AgentUpdateRequest, error) {
	var (
		u         = domain.AgentUpdateRequest{RequestID: requestID, RunnerID: runnerID}
		requested int64
		finished  sql.NullInt64
	)
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT from_version, to_version, requested_at, status, finished_at
		FROM runner_agent_updates WHERE request_id = ? AND runner_id = ?`, requestID, runnerID).
		Scan(&u.From, &u.To, &requested, &u.Status, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading agent update: %w", err)
	}
	u.RequestedAt = time.UnixMilli(requested).UTC()
	if finished.Valid {
		at := time.UnixMilli(finished.Int64).UTC()
		u.FinishedAt = &at
	}
	return &u, nil
}

// FinishAgentUpdate records an outcome of a request: its status is the latest one (an "updated" the new agent
// reported may still be rolled back), finished_at the first.
func (r *Repository) FinishAgentUpdate(ctx context.Context, runnerID, requestID, status string, at time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE runner_agent_updates SET status = ?,
		finished_at = COALESCE(finished_at, ?) WHERE request_id = ? AND runner_id = ?`,
		status, at.UnixMilli(), requestID, runnerID); err != nil {
		return fmt.Errorf("finishing agent update: %w", err)
	}
	return nil
}
