package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Mirror prunes (KIN-168): one row per Owner request, completed by the runner's result.

type removedMirror struct {
	Repository string `json:"repository"`
	Bytes      int64  `json:"bytes"`
}

// CreateMirrorPrune implements app.MirrorsRepo.
func (r *Repository) CreateMirrorPrune(ctx context.Context, p domain.MirrorPrune) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO mirror_prunes(id, runner_id, requested_by, requested_at,
		status) VALUES (?, ?, ?, ?, ?)`, p.ID, p.RunnerID, p.RequestedBy, ts(p.RequestedAt), string(p.Status)); err != nil {
		return fmt.Errorf("creating mirror prune: %w", err)
	}
	return nil
}

// SaveMirrorPrune implements app.MirrorsRepo.
func (r *Repository) SaveMirrorPrune(ctx context.Context, p domain.MirrorPrune) error {
	rm := make([]removedMirror, 0, len(p.Removed))
	for _, x := range p.Removed {
		rm = append(rm, removedMirror{x.Repository, x.Bytes})
	}
	b, err := json.Marshal(rm)
	if err != nil {
		return err
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE mirror_prunes SET status = ?, code = ?, removed = ?,
		skipped = ?, freed_bytes = ?, completed_at = ? WHERE id = ?`, string(p.Status), p.Code, string(b), p.Skipped,
		p.FreedBytes, nullTS(p.CompletedAt), p.ID)
	if err != nil {
		return fmt.Errorf("saving mirror prune: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const pruneCols = "id, runner_id, requested_by, requested_at, status, code, removed, skipped, freed_bytes, completed_at"

func scanPrune(row interface{ Scan(...any) error }) (domain.MirrorPrune, error) {
	var p domain.MirrorPrune
	var requested, status, removed string
	var completed sql.NullString
	if err := row.Scan(&p.ID, &p.RunnerID, &p.RequestedBy, &requested, &status, &p.Code, &removed, &p.Skipped,
		&p.FreedBytes, &completed); err != nil {
		return p, err
	}
	var err error
	if p.RequestedAt, err = parseTS(requested); err != nil {
		return p, err
	}
	if p.CompletedAt, err = parseNullTS(completed); err != nil {
		return p, err
	}
	var rm []removedMirror
	if err := json.Unmarshal([]byte(removed), &rm); err != nil {
		return p, err
	}
	p.Status, p.Removed = domain.PruneStatus(status), make([]domain.Mirror, 0, len(rm))
	for _, x := range rm {
		p.Removed = append(p.Removed, domain.Mirror{Repository: x.Repository, Bytes: x.Bytes})
	}
	return p, nil
}

// MirrorPrune implements app.MirrorsRepo.
func (r *Repository) MirrorPrune(ctx context.Context, id string) (domain.MirrorPrune, error) {
	p, err := scanPrune(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+pruneCols+" FROM mirror_prunes WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.ErrNotFound
	}
	if err != nil {
		return p, fmt.Errorf("loading mirror prune: %w", err)
	}
	return p, nil
}

// LatestMirrorPrune implements app.MirrorsRepo.
func (r *Repository) LatestMirrorPrune(ctx context.Context, runnerID string) (*domain.MirrorPrune, error) {
	p, err := scanPrune(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+pruneCols+
		" FROM mirror_prunes WHERE runner_id = ? ORDER BY requested_at DESC, rowid DESC LIMIT 1", runnerID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading the latest mirror prune: %w", err)
	}
	return &p, nil
}
