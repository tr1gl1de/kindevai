// Package sqlite stores the provisioning context: confirmed SSH host keys and provisioning jobs (no credentials).
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

const tsFormat = "2006-01-02T15:04:05.000000000Z07:00"

// Repository implements app.KnownHosts and app.Jobs.
type Repository struct{ db *sql.DB }

// New returns a repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

// KnownHost implements app.KnownHosts.
func (r *Repository) KnownHost(ctx context.Context, host string, port int) (domain.KnownHost, error) {
	var k domain.KnownHost
	var at string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT host, port, key_type, fingerprint, confirmed_by, confirmed_at
		FROM ssh_known_hosts WHERE host = ? AND port = ?`, host, port).
		Scan(&k.Host, &k.Port, &k.Key.Type, &k.Key.Fingerprint, &k.ConfirmedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return k, domain.ErrNotFound
	}
	if err != nil {
		return k, fmt.Errorf("reading known host: %w", err)
	}
	if k.ConfirmedAt, err = time.Parse(time.RFC3339Nano, at); err != nil {
		return k, fmt.Errorf("reading known host: %w", err)
	}
	return k, nil
}

// SaveKnownHost implements app.KnownHosts; an existing entry for host:port is never overwritten.
func (r *Repository) SaveKnownHost(ctx context.Context, k domain.KnownHost) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO ssh_known_hosts
		(host, port, key_type, fingerprint, confirmed_by, confirmed_at) VALUES (?, ?, ?, ?, ?, ?)`,
		k.Host, k.Port, k.Key.Type, k.Key.Fingerprint, k.ConfirmedBy, ts(k.ConfirmedAt))
	if err != nil {
		return fmt.Errorf("saving known host: %w", err)
	}
	return nil
}

// DeleteKnownHost implements app.KnownHosts.
func (r *Repository) DeleteKnownHost(ctx context.Context, host string, port int) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM ssh_known_hosts WHERE host = ? AND port = ?`, host, port)
	if err != nil {
		return fmt.Errorf("deleting known host: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const jobCols = `id, host, port, login_user, auth_method, privilege, status, preflight, plan, error_code, error, token_id,
	log, created_by, created_at, updated_at, finished_at`

func nullJSON(v any, present bool) (any, error) {
	if !present {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func jobArgs(j domain.Job) ([]any, error) {
	pf, err := nullJSON(j.Preflight, j.Preflight != nil)
	if err != nil {
		return nil, err
	}
	pl, err := nullJSON(j.Plan, j.Plan != nil)
	if err != nil {
		return nil, err
	}
	lg := j.Log
	if lg == nil {
		lg = []string{}
	}
	logJSON, err := json.Marshal(lg)
	if err != nil {
		return nil, err
	}
	var fin any
	if j.FinishedAt != nil {
		fin = ts(*j.FinishedAt)
	}
	return []any{j.ID, j.Target.Host, j.Target.Port, j.Target.User, string(j.Auth), string(j.Privilege), string(j.Status),
		pf, pl, j.ErrorCode, j.Error, j.TokenID, string(logJSON), j.CreatedBy, ts(j.CreatedAt), ts(j.UpdatedAt), fin}, nil
}

// CreateJob implements app.Jobs.
func (r *Repository) CreateJob(ctx context.Context, j domain.Job) error {
	args, err := jobArgs(j)
	if err != nil {
		return fmt.Errorf("encoding provisioning job: %w", err)
	}
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO provisioning_jobs (`+jobCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...); err != nil {
		return fmt.Errorf("saving provisioning job: %w", err)
	}
	return nil
}

// SaveJob implements app.Jobs.
func (r *Repository) SaveJob(ctx context.Context, j domain.Job) error {
	args, err := jobArgs(j)
	if err != nil {
		return fmt.Errorf("encoding provisioning job: %w", err)
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE provisioning_jobs SET host = ?, port = ?, login_user = ?,
		auth_method = ?, privilege = ?, status = ?, preflight = ?, plan = ?, error_code = ?, error = ?, token_id = ?,
		log = ?, created_by = ?, created_at = ?, updated_at = ?, finished_at = ? WHERE id = ?`, append(args[1:], j.ID)...)
	if err != nil {
		return fmt.Errorf("saving provisioning job: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

func scanJob(row scanner) (domain.Job, error) {
	var j domain.Job
	var auth, priv, status, logJSON, created, updated string
	var pf, pl, fin sql.NullString
	err := row.Scan(&j.ID, &j.Target.Host, &j.Target.Port, &j.Target.User, &auth, &priv, &status, &pf, &pl,
		&j.ErrorCode, &j.Error, &j.TokenID, &logJSON, &j.CreatedBy, &created, &updated, &fin)
	if errors.Is(err, sql.ErrNoRows) {
		return j, domain.ErrNotFound
	}
	if err != nil {
		return j, fmt.Errorf("reading provisioning job: %w", err)
	}
	j.Auth, j.Privilege, j.Status = domain.AuthMethod(auth), domain.Privilege(priv), domain.Status(status)
	if pf.Valid {
		j.Preflight = &domain.Preflight{}
		err = errors.Join(err, json.Unmarshal([]byte(pf.String), j.Preflight))
	}
	if pl.Valid {
		j.Plan = &domain.Plan{}
		err = errors.Join(err, json.Unmarshal([]byte(pl.String), j.Plan))
	}
	err = errors.Join(err, json.Unmarshal([]byte(logJSON), &j.Log))
	var e1, e2 error
	j.CreatedAt, e1 = time.Parse(time.RFC3339Nano, created)
	j.UpdatedAt, e2 = time.Parse(time.RFC3339Nano, updated)
	err = errors.Join(err, e1, e2)
	if fin.Valid {
		t, e := time.Parse(time.RFC3339Nano, fin.String)
		j.FinishedAt, err = &t, errors.Join(err, e)
	}
	if err != nil {
		return j, fmt.Errorf("reading provisioning job %s: %w", j.ID, err)
	}
	return j, nil
}

// Job implements app.Jobs.
func (r *Repository) Job(ctx context.Context, id string) (domain.Job, error) {
	return scanJob(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+jobCols+` FROM provisioning_jobs WHERE id = ?`, id))
}

func (r *Repository) list(ctx context.Context, q string, args ...any) ([]domain.Job, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing provisioning jobs: %w", err)
	}
	defer rows.Close()
	var out []domain.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing provisioning jobs: %w", err)
	}
	return out, nil
}

// Jobs implements app.Jobs: the latest first.
func (r *Repository) Jobs(ctx context.Context, limit int) ([]domain.Job, error) {
	return r.list(ctx, `SELECT `+jobCols+` FROM provisioning_jobs ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
}

// Unfinished implements app.Jobs.
func (r *Repository) Unfinished(ctx context.Context) ([]domain.Job, error) {
	return r.list(ctx, `SELECT `+jobCols+` FROM provisioning_jobs
		WHERE status NOT IN ('succeeded', 'failed', 'cancelled') ORDER BY created_at`)
}
