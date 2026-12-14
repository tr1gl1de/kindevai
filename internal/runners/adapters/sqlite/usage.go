package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// CLI usage-limit snapshots (KIN-142); implements app.UsageRepo.

type windowJSON struct {
	Kind          string     `json:"kind"`
	UsedPercent   float64    `json:"usedPercent"`
	ResetsAt      *time.Time `json:"resetsAt,omitempty"`
	WindowMinutes int        `json:"windowMinutes,omitempty"`
}

// SaveUsage upserts the snapshot of its runner and CLI unless the stored one was observed later; it reports
// whether it was stored. observed_at compares as TEXT: correct because ts() is fixed-width UTC (tsFormat). The alert marks are kept (SaveUsageMarks changes them).
func (r *Repository) SaveUsage(ctx context.Context, s domain.UsageSnapshot) (bool, error) {
	ws := make([]windowJSON, 0, len(s.Windows))
	for _, w := range s.Windows {
		ws = append(ws, windowJSON(w))
	}
	b, err := json.Marshal(ws)
	if err != nil {
		return false, err
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO runner_cli_usage
		(runner_id, cli, account, status, source, windows, observed_at, received_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(runner_id, cli) DO UPDATE SET account = excluded.account, status = excluded.status,
		  source = excluded.source, windows = excluded.windows, observed_at = excluded.observed_at,
		  received_at = excluded.received_at
		WHERE excluded.observed_at >= runner_cli_usage.observed_at`,
		s.RunnerID, s.CLI, s.Account, s.Status, s.Source, string(b), ts(s.ObservedAt), ts(s.ReceivedAt))
	if err != nil {
		if db.IsForeignKeyViolation(err) {
			return false, domain.ErrNotFound
		}
		return false, fmt.Errorf("storing CLI usage: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SaveUsageMarks replaces the unresolved alert marks of a runner's CLI.
func (r *Repository) SaveUsageMarks(ctx context.Context, runnerID, cli string, marks []domain.UsageMark) error {
	if marks == nil {
		marks = []domain.UsageMark{}
	}
	b, err := json.Marshal(marks)
	if err != nil {
		return err
	}
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE runner_cli_usage SET alerts = ? WHERE runner_id = ? AND cli = ?`,
		string(b), runnerID, cli); err != nil {
		return fmt.Errorf("storing CLI usage alerts: %w", err)
	}
	return nil
}

// Usage returns the stored snapshots of one runner ("": every runner), by runner and CLI.
func (r *Repository) Usage(ctx context.Context, runnerID string) ([]app.UsageRecord, error) {
	q := `SELECT runner_id, cli, account, status, source, windows, observed_at, received_at, alerts FROM runner_cli_usage`
	var args []any
	if runnerID != "" {
		q += ` WHERE runner_id = ?`
		args = append(args, runnerID)
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q+` ORDER BY runner_id, cli`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading CLI usage: %w", err)
	}
	defer rows.Close()
	var out []app.UsageRecord
	for rows.Next() {
		var rec app.UsageRecord
		var ws, observed, received, marks string
		s := &rec.Snapshot
		if err := rows.Scan(&s.RunnerID, &s.CLI, &s.Account, &s.Status, &s.Source, &ws, &observed, &received, &marks); err != nil {
			return nil, fmt.Errorf("reading CLI usage: %w", err)
		}
		var wj []windowJSON
		var errO, errR error
		s.ObservedAt, errO = parseTS(observed)
		s.ReceivedAt, errR = parseTS(received)
		if err := errors.Join(json.Unmarshal([]byte(ws), &wj), json.Unmarshal([]byte(marks), &rec.Marks), errO, errR); err != nil {
			return nil, fmt.Errorf("reading CLI usage: %w", err)
		}
		s.Windows = make([]domain.UsageWindow, 0, len(wj))
		for _, w := range wj {
			s.Windows = append(s.Windows, domain.UsageWindow(w))
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
