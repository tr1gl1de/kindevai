package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// Node metrics (KIN-209): one row per runner, replaced by each accepted runner.metrics.

var _ app.MetricsRepo = (*Repository)(nil)

// SaveNodeMetrics implements app.MetricsRepo.
func (r *Repository) SaveNodeMetrics(ctx context.Context, s app.NodeMetricsSnapshot) error {
	m := s.Metrics
	m.Hardware = nil
	sample, err := json.Marshal(m)
	if err != nil {
		return err
	}
	var hw sql.NullString
	if s.Hardware != nil {
		b, err := json.Marshal(s.Hardware)
		if err != nil {
			return err
		}
		hw = sql.NullString{String: string(b), Valid: true}
	}
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO node_metrics_latest(runner_id, sample, hardware,
		sampled_at, received_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(runner_id) DO UPDATE SET sample = excluded.sample,
		hardware = COALESCE(excluded.hardware, node_metrics_latest.hardware), sampled_at = excluded.sampled_at,
		received_at = excluded.received_at`, s.RunnerID, string(sample), hw, ts(s.SampledAt), ts(s.ReceivedAt)); err != nil {
		return fmt.Errorf("saving node metrics: %w", err)
	}
	return nil
}

// NodeMetrics implements app.MetricsRepo.
func (r *Repository) NodeMetrics(ctx context.Context, runnerID string) (*app.NodeMetricsSnapshot, error) {
	var sample, sampled, received string
	var hw sql.NullString
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT sample, hardware, sampled_at, received_at
		FROM node_metrics_latest WHERE runner_id = ?`, runnerID).Scan(&sample, &hw, &sampled, &received)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading node metrics: %w", err)
	}
	s := app.NodeMetricsSnapshot{RunnerID: runnerID}
	if err := json.Unmarshal([]byte(sample), &s.Metrics); err != nil {
		return nil, fmt.Errorf("decoding node metrics: %w", err)
	}
	if hw.Valid {
		s.Hardware = &protocol.Hardware{}
		if err := json.Unmarshal([]byte(hw.String), s.Hardware); err != nil {
			return nil, fmt.Errorf("decoding node hardware: %w", err)
		}
	}
	if s.SampledAt, err = parseTS(sampled); err != nil {
		return nil, err
	}
	if s.ReceivedAt, err = parseTS(received); err != nil {
		return nil, err
	}
	return &s, nil
}
