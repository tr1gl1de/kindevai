package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// AI CLI installs the Control Plane asked runners for (KIN-290).

const cliInstallRetention = 90 * 24 * time.Hour

const cliInstallColumns = `request_id, runner_id, cli, requested_at, status, version, code, finished_at`

// RecordCLIInstall stores a request and drops the runner's requests older than cliInstallRetention.
func (r *Repository) RecordCLIInstall(ctx context.Context, i domain.CLIInstall) error {
	conn := db.Conn(ctx, r.db)
	if _, err := conn.ExecContext(ctx, `DELETE FROM runner_cli_installs WHERE runner_id = ? AND requested_at < ?`,
		i.RunnerID, i.RequestedAt.Add(-cliInstallRetention).UnixMilli()); err != nil {
		return fmt.Errorf("dropping old CLI installs: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO runner_cli_installs(request_id, runner_id, cli, requested_at) VALUES (?, ?, ?, ?)`,
		i.RequestID, i.RunnerID, i.CLI, i.RequestedAt.UnixMilli()); err != nil {
		return fmt.Errorf("recording CLI install: %w", err)
	}
	return nil
}

// CLIInstall returns request requestID of runnerID; nil when it was never sent to that runner.
func (r *Repository) CLIInstall(ctx context.Context, runnerID, requestID string) (*domain.CLIInstall, error) {
	m, err := r.cliInstalls(ctx, `WHERE runner_id = ? AND request_id = ?`, runnerID, requestID)
	return one(m, runnerID), err
}

// LatestCLIInstalls is each runner's latest request since since; runnerID "" for all runners.
func (r *Repository) LatestCLIInstalls(ctx context.Context, runnerID string, since time.Time) (map[string]domain.CLIInstall, error) {
	return r.cliInstalls(ctx, `WHERE requested_at >= ? AND (? = '' OR runner_id = ?) ORDER BY requested_at, rowid`, since.UnixMilli(), runnerID, runnerID)
}

func one(m map[string]domain.CLIInstall, id string) *domain.CLIInstall {
	if i, ok := m[id]; ok {
		return &i
	}
	return nil
}

func (r *Repository) cliInstalls(ctx context.Context, where string, args ...any) (map[string]domain.CLIInstall, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+cliInstallColumns+` FROM runner_cli_installs `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("loading CLI installs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]domain.CLIInstall{}
	for rows.Next() {
		var (
			i        domain.CLIInstall
			at       int64
			finished sql.NullInt64
		)
		if err := rows.Scan(&i.RequestID, &i.RunnerID, &i.CLI, &at, &i.Status, &i.Version, &i.Code, &finished); err != nil {
			return nil, fmt.Errorf("loading CLI installs: %w", err)
		}
		i.RequestedAt = time.UnixMilli(at).UTC()
		if finished.Valid {
			f := time.UnixMilli(finished.Int64).UTC()
			i.FinishedAt = &f
		}
		out[i.RunnerID] = i // ordered by time: the latest wins
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading CLI installs: %w", err)
	}
	return out, nil
}

// FinishCLIInstall records the first outcome of a request.
func (r *Repository) FinishCLIInstall(ctx context.Context, i domain.CLIInstall) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE runner_cli_installs SET status = ?, version = ?, code = ?, finished_at = ?
		WHERE request_id = ? AND runner_id = ? AND finished_at IS NULL`,
		i.Status, i.Version, i.Code, i.FinishedAt.UnixMilli(), i.RequestID, i.RunnerID); err != nil {
		return fmt.Errorf("finishing CLI install: %w", err)
	}
	return nil
}
