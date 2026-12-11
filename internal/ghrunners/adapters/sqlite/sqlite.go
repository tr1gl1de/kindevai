// Package sqlite stores the ghrunners context (migration 0059). Every statement runs on db.Conn, so a use case's
// writes, its runner commands, outbox messages and audit record commit together.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

const tsFormat = "2006-01-02T15:04:05.000000000Z07:00"

// Repository implements app.Repo.
type Repository struct{ db *sql.DB }

var _ app.Repo = (*Repository)(nil)

// New returns a repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func nullTS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func parseTS(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }

func parseNullTS(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := parseTS(s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Node implements app.Repo.
func (r *Repository) Node(ctx context.Context, id string) (domain.Node, error) {
	n := domain.Node{ID: id}
	var refused, policy, by, at, statusAt, critBy, critAt, foreignAt, sched sql.NullString
	var foreign sql.NullInt64
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT generation, reported_generation, refused, budget_cpu_millis,
		budget_memory_bytes, policy, policy_updated_by, policy_updated_at, status_at, critical_apps, critical_apps_by,
		critical_apps_at, foreign_containers, foreign_at, schedule, on_boot FROM ghrunner_nodes WHERE node_id = ?`, id).
		Scan(&n.Generation, &n.ReportedGeneration, &refused, &n.BudgetCPUMillis, &n.BudgetMemoryBytes, &policy, &by, &at,
			&statusAt, &n.CriticalApps, &critBy, &critAt, &foreign, &foreignAt, &sched, &n.OnBoot)
	if errors.Is(err, sql.ErrNoRows) {
		return n, nil
	}
	if err != nil {
		return n, fmt.Errorf("loading ghrunner node: %w", err)
	}
	n.Refused, n.PolicyJSON, n.PolicyUpdatedBy, n.ScheduleJSON = refused.String, policy.String, by.String, sched.String
	if n.PolicyUpdatedAt, err = parseNullTS(at); err != nil {
		return n, err
	}
	if n.StatusAt, err = parseNullTS(statusAt); err != nil {
		return n, err
	}
	n.CriticalAppsBy = critBy.String
	if n.CriticalAppsAt, err = parseNullTS(critAt); err != nil {
		return n, err
	}
	if foreign.Valid {
		c := int(foreign.Int64)
		n.ForeignContainers = &c
	}
	if n.ForeignAt, err = parseNullTS(foreignAt); err != nil {
		return n, err
	}
	return n, nil
}

// SaveNode implements app.Repo.
func (r *Repository) SaveNode(ctx context.Context, n domain.Node) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO ghrunner_nodes(node_id, generation, reported_generation,
		refused, budget_cpu_millis, budget_memory_bytes, policy, policy_updated_by, policy_updated_at, status_at,
		critical_apps, critical_apps_by, critical_apps_at, foreign_containers, foreign_at, schedule, on_boot)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(node_id) DO UPDATE SET generation = excluded.generation,
		reported_generation = excluded.reported_generation, refused = excluded.refused,
		budget_cpu_millis = excluded.budget_cpu_millis, budget_memory_bytes = excluded.budget_memory_bytes,
		policy = excluded.policy, policy_updated_by = excluded.policy_updated_by,
		policy_updated_at = excluded.policy_updated_at, status_at = excluded.status_at,
		critical_apps = excluded.critical_apps, critical_apps_by = excluded.critical_apps_by,
		critical_apps_at = excluded.critical_apps_at, foreign_containers = excluded.foreign_containers,
		foreign_at = excluded.foreign_at, schedule = excluded.schedule, on_boot = excluded.on_boot`,
		n.ID, n.Generation, n.ReportedGeneration, nullStr(n.Refused), n.BudgetCPUMillis, n.BudgetMemoryBytes,
		nullStr(n.PolicyJSON), nullStr(n.PolicyUpdatedBy), nullTS(n.PolicyUpdatedAt), nullTS(n.StatusAt),
		n.CriticalApps, nullStr(n.CriticalAppsBy), nullTS(n.CriticalAppsAt), nullInt(n.ForeignContainers), nullTS(n.ForeignAt),
		nullStr(n.ScheduleJSON), n.OnBoot)
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("saving ghrunner node: %w", err)
	}
	return nil
}

const runnerCols = `id, node_id, repo_id, installation_id, repo_full_name, repo_gone, name, labels, image, docker_mode,
	sidecar_image, trusted_host_socket, cpu_millis, memory_bytes, swap_bytes, cpu_weight, priority, drain_timeout_sec,
	desired, manual_off, removed_generation, github_runner_id, registration, op_id, op_kind, op_at, actual, reason,
	reason_detail, changed_at, reported_at, usage, created_by, created_at, updated_at, schedule`

// runnerSelect loads runners with their repository's privacy from the latest listing (ghrunner_repos; a repository
// not listed counts as public, fail closed): the guards on public repositories need it (KIN-217, KIN-223).
const runnerSelect = "SELECT " + runnerCols +
	", COALESCE((SELECT p.private FROM ghrunner_repos p WHERE p.repo_id = ghrunners.repo_id), 0) FROM ghrunners"

type scanner interface{ Scan(dest ...any) error }

func scanRunner(row scanner) (domain.Runner, error) {
	var x domain.Runner
	var labels, created, updated string
	var gone, trusted, manualOff, private int
	var opID, opKind, opAt, changed, reported, usage, sched sql.NullString
	sp := &x.Spec
	err := row.Scan(&x.ID, &x.NodeID, &x.Repo.ID, &x.Repo.InstallationID, &x.Repo.FullName, &gone, &x.Name, &labels,
		&sp.Image, &sp.DockerMode, &sp.SidecarImage, &trusted, &sp.Resources.CPUMillis, &sp.Resources.MemoryBytes,
		&sp.Resources.SwapBytes, &sp.Resources.CPUWeight, &sp.Priority, &sp.DrainTimeoutSec, &x.Desired, &manualOff,
		&x.RemovedGeneration, &x.GitHubRunnerID, &x.Registration, &opID, &opKind, &opAt, &x.Status.Actual,
		&x.Status.Reason, &x.Status.ReasonDetail, &changed, &reported, &usage, &x.CreatedBy, &created, &updated, &sched, &private)
	if errors.Is(err, sql.ErrNoRows) {
		return x, domain.ErrNotFound
	}
	if err != nil {
		return x, fmt.Errorf("loading ghrunner: %w", err)
	}
	x.Repo.Gone, sp.TrustedHostSocket, x.ManualOff, x.Repo.Private = gone == 1, trusted == 1, manualOff == 1, private == 1
	x.Status.UsageJSON, x.ScheduleJSON = usage.String, sched.String
	if err := json.Unmarshal([]byte(labels), &sp.Labels); err != nil {
		return x, fmt.Errorf("decoding ghrunner labels: %w", err)
	}
	if opID.Valid {
		at, err := parseTS(opAt.String)
		if err != nil {
			return x, err
		}
		x.Op = &domain.Operation{ID: opID.String, Kind: opKind.String, At: at}
	}
	if x.Status.ChangedAt, err = parseNullTS(changed); err != nil {
		return x, err
	}
	if x.Status.ReportedAt, err = parseNullTS(reported); err != nil {
		return x, err
	}
	if x.CreatedAt, err = parseTS(created); err != nil {
		return x, err
	}
	if x.UpdatedAt, err = parseTS(updated); err != nil {
		return x, err
	}
	return x, nil
}

// Runners implements app.Repo.
func (r *Repository) Runners(ctx context.Context, nodeID string) ([]domain.Runner, error) {
	q, args := runnerSelect+" ORDER BY created_at, id", []any{}
	if nodeID != "" {
		q, args = runnerSelect+" WHERE node_id = ? ORDER BY created_at, id", []any{nodeID}
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing ghrunners: %w", err)
	}
	defer rows.Close()
	out := []domain.Runner{}
	for rows.Next() {
		x, err := scanRunner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Runner implements app.Repo.
func (r *Repository) Runner(ctx context.Context, id string) (domain.Runner, error) {
	return scanRunner(db.Conn(ctx, r.db).QueryRowContext(ctx, runnerSelect+" WHERE id = ?", id))
}

func runnerArgs(x domain.Runner) ([]any, error) {
	labels, err := json.Marshal(x.Spec.Labels)
	if err != nil {
		return nil, err
	}
	var opID, opKind, opAt any
	if x.Op != nil {
		opID, opKind, opAt = x.Op.ID, x.Op.Kind, ts(x.Op.At)
	}
	sp := x.Spec
	return []any{x.ID, x.NodeID, x.Repo.ID, x.Repo.InstallationID, x.Repo.FullName, b2i(x.Repo.Gone), x.Name, string(labels),
		sp.Image, sp.DockerMode, sp.SidecarImage, b2i(sp.TrustedHostSocket), sp.Resources.CPUMillis, sp.Resources.MemoryBytes,
		sp.Resources.SwapBytes, sp.Resources.CPUWeight, sp.Priority, sp.DrainTimeoutSec, x.Desired, b2i(x.ManualOff),
		x.RemovedGeneration, x.GitHubRunnerID, x.Registration, opID, opKind, opAt, x.Status.Actual, x.Status.Reason,
		x.Status.ReasonDetail, nullTS(x.Status.ChangedAt), nullTS(x.Status.ReportedAt), nullStr(x.Status.UsageJSON),
		x.CreatedBy, ts(x.CreatedAt), ts(x.UpdatedAt), nullStr(x.ScheduleJSON)}, nil
}

// CreateRunner implements app.Repo.
func (r *Repository) CreateRunner(ctx context.Context, x domain.Runner) error {
	args, err := runnerArgs(x)
	if err != nil {
		return err
	}
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, "INSERT INTO ghrunners("+runnerCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("creating ghrunner: %w", err)
	}
	return nil
}

// SaveRunner implements app.Repo.
func (r *Repository) SaveRunner(ctx context.Context, x domain.Runner) error {
	args, err := runnerArgs(x)
	if err != nil {
		return err
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE ghrunners SET node_id = ?2, repo_id = ?3, installation_id = ?4,
		repo_full_name = ?5, repo_gone = ?6, name = ?7, labels = ?8, image = ?9, docker_mode = ?10, sidecar_image = ?11,
		trusted_host_socket = ?12, cpu_millis = ?13, memory_bytes = ?14, swap_bytes = ?15, cpu_weight = ?16, priority = ?17,
		drain_timeout_sec = ?18, desired = ?19, manual_off = ?20, removed_generation = ?21, github_runner_id = ?22,
		registration = ?23, op_id = ?24, op_kind = ?25, op_at = ?26, actual = ?27, reason = ?28, reason_detail = ?29,
		changed_at = ?30, reported_at = ?31, usage = ?32, created_by = ?33, created_at = ?34, updated_at = ?35,
		schedule = ?36 WHERE id = ?1`, args...)
	if err != nil {
		return fmt.Errorf("saving ghrunner: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteRunner implements app.Repo.
func (r *Repository) DeleteRunner(ctx context.Context, id string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM ghrunners WHERE id = ?", id); err != nil {
		return fmt.Errorf("deleting ghrunner: %w", err)
	}
	return nil
}

const repoCols = "repo_id, installation_id, full_name, private, archived, gone, synced_at"

func scanRepo(row scanner) (domain.Repository, error) {
	var x domain.Repository
	var private, archived, gone int
	var synced string
	err := row.Scan(&x.ID, &x.InstallationID, &x.FullName, &private, &archived, &gone, &synced)
	if errors.Is(err, sql.ErrNoRows) {
		return x, domain.ErrNotFound
	}
	if err != nil {
		return x, fmt.Errorf("loading repository: %w", err)
	}
	x.Private, x.Archived, x.Gone = private == 1, archived == 1, gone == 1
	x.SyncedAt, err = parseTS(synced)
	return x, err
}

// Repositories implements app.Repo.
func (r *Repository) Repositories(ctx context.Context) ([]domain.Repository, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, "SELECT "+repoCols+" FROM ghrunner_repos ORDER BY full_name, repo_id")
	if err != nil {
		return nil, fmt.Errorf("listing repositories: %w", err)
	}
	defer rows.Close()
	out := []domain.Repository{}
	for rows.Next() {
		x, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Repository implements app.Repo.
func (r *Repository) Repository(ctx context.Context, id int64) (domain.Repository, error) {
	return scanRepo(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+repoCols+" FROM ghrunner_repos WHERE repo_id = ?", id))
}

// SaveRepository implements app.Repo.
func (r *Repository) SaveRepository(ctx context.Context, x domain.Repository) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, "INSERT INTO ghrunner_repos("+repoCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo_id) DO UPDATE SET installation_id = excluded.installation_id, full_name = excluded.full_name,
		private = excluded.private, archived = excluded.archived, gone = excluded.gone, synced_at = excluded.synced_at`,
		x.ID, x.InstallationID, x.FullName, b2i(x.Private), b2i(x.Archived), b2i(x.Gone), ts(x.SyncedAt))
	if err != nil {
		return fmt.Errorf("saving repository: %w", err)
	}
	return nil
}

// RecordDecision implements app.Repo.
func (r *Repository) RecordDecision(ctx context.Context, d app.Decision) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO ghrunner_decisions(node_id, decision_id, runner_id, at,
		action, reason, detail, received_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(node_id, decision_id) DO NOTHING`,
		d.NodeID, d.ID, d.RunnerID, ts(d.At), d.Action, d.Reason, d.Detail, ts(d.ReceivedAt))
	if db.IsForeignKeyViolation(err) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("recording decision: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Decisions implements app.Repo.
func (r *Repository) Decisions(ctx context.Context, nodeID string, limit int) ([]app.Decision, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT decision_id, runner_id, at, action, reason, detail, received_at
		FROM ghrunner_decisions WHERE node_id = ? ORDER BY received_at DESC, decision_id LIMIT ?`, nodeID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing decisions: %w", err)
	}
	defer rows.Close()
	out := []app.Decision{}
	for rows.Next() {
		d := app.Decision{NodeID: nodeID}
		var at, received string
		if err := rows.Scan(&d.ID, &d.RunnerID, &at, &d.Action, &d.Reason, &d.Detail, &received); err != nil {
			return nil, fmt.Errorf("listing decisions: %w", err)
		}
		if d.At, err = parseTS(at); err != nil {
			return nil, err
		}
		if d.ReceivedAt, err = parseTS(received); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PurgeDecisions implements app.Repo.
func (r *Repository) PurgeDecisions(ctx context.Context, before time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM ghrunner_decisions WHERE received_at < ?", ts(before)); err != nil {
		return fmt.Errorf("purging decisions: %w", err)
	}
	return nil
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
