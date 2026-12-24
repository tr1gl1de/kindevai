// Package sqlite stores the approvals context: project risk policies and approvals. Every statement runs on
// db.Conn, so an approval commits together with the workflow change, audit event and outbox message it belongs to.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

const tsFormat = "2006-01-02T15:04:05.000000000Z07:00"

// Repository implements app.Repository.
type Repository struct{ db *sql.DB }

// New returns a repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func (r *Repository) conn(ctx context.Context) db.Executor { return db.Conn(ctx, r.db) }

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type ruleJSON struct {
	Category string   `json:"category"`
	Risk     string   `json:"risk"`
	Patterns []string `json:"patterns"`
}

type findingJSON struct {
	Category   string `json:"category"`
	Risk       string `json:"risk"`
	Pattern    string `json:"pattern"`
	Repository string `json:"repository"`
	Path       string `json:"path"`
}

// Policy loads the project's policy; ok is false when the project uses the default.
func (r *Repository) Policy(ctx context.Context, projectID string) (domain.Policy, bool, error) {
	var raw string
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT rules_json FROM risk_policies WHERE project_id = ?`, projectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Policy{}, false, nil
	}
	if err != nil {
		return domain.Policy{}, false, fmt.Errorf("reading risk policy: %w", err)
	}
	var rules []ruleJSON
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return domain.Policy{}, false, fmt.Errorf("decoding risk policy: %w", err)
	}
	in := make([]domain.Rule, 0, len(rules))
	for _, x := range rules {
		in = append(in, domain.Rule{Category: domain.Category(x.Category), Risk: domain.Risk(x.Risk), Patterns: x.Patterns})
	}
	p, err := domain.NewPolicy(in)
	if err != nil {
		return domain.Policy{}, false, fmt.Errorf("stored risk policy: %w", err)
	}
	return p, true, nil
}

// SavePolicy inserts or replaces the project's policy.
func (r *Repository) SavePolicy(ctx context.Context, projectID string, p domain.Policy, by string, at time.Time) error {
	rules := make([]ruleJSON, 0, len(p.Rules))
	for _, x := range p.Rules {
		rules = append(rules, ruleJSON{Category: string(x.Category), Risk: string(x.Risk), Patterns: x.Patterns})
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO risk_policies(project_id, rules_json, updated_by, updated_at)
		VALUES (?, ?, ?, ?) ON CONFLICT(project_id) DO UPDATE SET rules_json = excluded.rules_json,
		updated_by = excluded.updated_by, updated_at = excluded.updated_at`, projectID, string(raw), nullStr(by), ts(at))
	if db.IsForeignKeyViolation(err) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("saving risk policy: %w", err)
	}
	return nil
}

// DeletePolicy removes the project's own policy, if it has one.
func (r *Repository) DeletePolicy(ctx context.Context, projectID string) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM risk_policies WHERE project_id = ?", projectID); err != nil {
		return fmt.Errorf("deleting risk policy: %w", err)
	}
	return nil
}

const approvalCols = `id, project_id, task_id, task_title, plan_revision, plan_hash, scope, reason, step_key, step_id,
	paths_json, risk, proposed_risk, findings_json, state, approver_id, approver, comment, requested_at, decided_at,
	conflict_round, resolution_json, reviewed_fp`

// resolutionJSON is the stored form of domain.Resolution (KIN-389).
type resolutionJSON struct {
	Repository string `json:"repository,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Tests      string `json:"tests,omitempty"`
	Reviewed   bool   `json:"reviewed,omitempty"`
	Beyond     bool   `json:"beyond,omitempty"`
}

// storedReason maps a conflict resolution's approval to the reason the table's CHECK takes: 'plan' with
// conflict_round >= 1 (KIN-389, an additive migration); round and resolution are its own columns.
func storedReason(a domain.Approval) (reason domain.Reason, round int, resolution string, err error) {
	if a.Reason != domain.ReasonConflictResolved || a.Resolution == nil {
		return a.Reason, 0, "{}", nil
	}
	r := a.Resolution
	b, err := json.Marshal(resolutionJSON{Repository: r.Repository, Summary: r.Summary, Tests: r.Tests, Reviewed: r.Reviewed,
		Beyond: r.Beyond})
	return domain.ReasonPlan, r.Round, string(b), err
}

func encode(a domain.Approval) (paths, findings string, err error) {
	p, err := json.Marshal(a.Paths)
	if err != nil {
		return "", "", err
	}
	fs := make([]findingJSON, 0, len(a.Findings))
	for _, f := range a.Findings {
		fs = append(fs, findingJSON{Category: string(f.Category), Risk: string(f.Risk), Pattern: f.Pattern,
			Repository: f.Repository, Path: f.Path})
	}
	f, err := json.Marshal(fs)
	if err != nil {
		return "", "", err
	}
	return string(p), string(f), nil
}

func nullTS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// Create inserts an approval; app.ErrDuplicatePending when the task has a pending one of the same scope and step.
func (r *Repository) Create(ctx context.Context, a domain.Approval) error {
	paths, findings, err := encode(a)
	if err != nil {
		return err
	}
	reason, round, resolution, err := storedReason(a)
	if err != nil {
		return err
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO approvals(`+approvalCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ProjectID, a.TaskID, a.TaskTitle, a.Revision, a.PlanHash, a.Scope, reason, a.StepKey, a.StepID,
		paths, a.Risk, a.ProposedRisk, findings, a.State, nullStr(a.ApproverID), a.Approver, a.Comment,
		ts(a.RequestedAt), nullTS(a.DecidedAt), round, resolution, a.Reviewed)
	switch {
	case db.IsUniqueViolation(err):
		return app.ErrDuplicatePending
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s revision %d: %w", a.TaskID, a.Revision, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating approval: %w", err)
	}
	return nil
}

// Save stores the decision of a pending approval; app.ErrConflict when it is no longer pending.
func (r *Repository) Save(ctx context.Context, a domain.Approval) error {
	res, err := r.conn(ctx).ExecContext(ctx, `UPDATE approvals SET state = ?, approver_id = ?, approver = ?,
		comment = ?, decided_at = ?, reviewed_fp = ? WHERE id = ? AND state = 'pending'`,
		a.State, nullStr(a.ApproverID), a.Approver, a.Comment, nullTS(a.DecidedAt), a.Reviewed, a.ID)
	if err != nil {
		return fmt.Errorf("saving approval: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return app.ErrConflict
	}
	return nil
}

// Refresh updates the risk and findings of a pending approval (KIN-514: a new round changed what is to be merged).
func (r *Repository) Refresh(ctx context.Context, a domain.Approval) error {
	_, findings, err := encode(a)
	if err != nil {
		return err
	}
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE approvals SET risk = ?, findings_json = ?
		WHERE id = ? AND state = 'pending'`, a.Risk, findings, a.ID); err != nil {
		return fmt.Errorf("refreshing approval: %w", err)
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

func scan(row scanner) (domain.Approval, error) {
	var a domain.Approval
	var paths, findings, requested, resolution string
	var round int
	var approverID, decided sql.NullString
	err := row.Scan(&a.ID, &a.ProjectID, &a.TaskID, &a.TaskTitle, &a.Revision, &a.PlanHash, &a.Scope, &a.Reason,
		&a.StepKey, &a.StepID, &paths, &a.Risk, &a.ProposedRisk, &findings, &a.State, &approverID, &a.Approver,
		&a.Comment, &requested, &decided, &round, &resolution, &a.Reviewed)
	if err != nil {
		return a, err
	}
	if round > 0 {
		var r resolutionJSON
		if err := json.Unmarshal([]byte(resolution), &r); err != nil {
			return a, fmt.Errorf("decoding approval resolution: %w", err)
		}
		a.Reason = domain.ReasonConflictResolved
		a.Resolution = &domain.Resolution{Repository: r.Repository, Round: round, Summary: r.Summary, Tests: r.Tests,
			Reviewed: r.Reviewed, Beyond: r.Beyond}
	}
	a.ApproverID = approverID.String
	if err := json.Unmarshal([]byte(paths), &a.Paths); err != nil {
		return a, fmt.Errorf("decoding approval paths: %w", err)
	}
	var fs []findingJSON
	if err := json.Unmarshal([]byte(findings), &fs); err != nil {
		return a, fmt.Errorf("decoding approval findings: %w", err)
	}
	a.Findings = make([]domain.Finding, 0, len(fs))
	for _, f := range fs {
		a.Findings = append(a.Findings, domain.Finding{Category: domain.Category(f.Category), Risk: domain.Risk(f.Risk),
			Pattern: f.Pattern, Repository: f.Repository, Path: f.Path})
	}
	if a.RequestedAt, err = time.Parse(time.RFC3339Nano, requested); err != nil {
		return a, err
	}
	if decided.Valid {
		t, err := time.Parse(time.RFC3339Nano, decided.String)
		if err != nil {
			return a, err
		}
		a.DecidedAt = &t
	}
	return a, nil
}

func (r *Repository) query(ctx context.Context, q string, args ...any) ([]domain.Approval, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing approvals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Approval{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("reading approval: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Get loads an approval.
func (r *Repository) Get(ctx context.Context, id string) (domain.Approval, error) {
	a, err := scan(r.conn(ctx).QueryRowContext(ctx, `SELECT `+approvalCols+` FROM approvals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrNotFound
	}
	if err != nil {
		return a, fmt.Errorf("reading approval: %w", err)
	}
	return a, nil
}

// ForTask lists the task's approvals, oldest first.
func (r *Repository) ForTask(ctx context.Context, taskID string) ([]domain.Approval, error) {
	return r.query(ctx, `SELECT `+approvalCols+` FROM approvals WHERE task_id = ? ORDER BY requested_at, rowid`, taskID)
}

// List returns approvals matching f, newest first.
func (r *Repository) List(ctx context.Context, f app.Filter) ([]domain.Approval, error) {
	var where []string
	var args []any
	if !f.AllProjects {
		if len(f.ProjectIDs) == 0 {
			return []domain.Approval{}, nil
		}
		where = append(where, "project_id IN (?"+strings.Repeat(", ?", len(f.ProjectIDs)-1)+")")
		for _, id := range f.ProjectIDs {
			args = append(args, id)
		}
	}
	if len(f.States) > 0 {
		where = append(where, "state IN (?"+strings.Repeat(", ?", len(f.States)-1)+")")
		for _, s := range f.States {
			args = append(args, string(s))
		}
	}
	if f.TaskID != "" {
		where = append(where, "task_id = ?")
		args = append(args, f.TaskID)
	}
	q := `SELECT ` + approvalCols + ` FROM approvals`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > app.MaxList {
		limit = app.MaxList
	}
	q += " ORDER BY requested_at DESC, rowid DESC LIMIT ?"
	args = append(args, limit)
	return r.query(ctx, q, args...)
}

// PendingIn lists every pending approval of the projects, oldest first (KIN-244).
func (r *Repository) PendingIn(ctx context.Context, projectIDs []string) ([]domain.Approval, error) {
	if len(projectIDs) == 0 {
		return []domain.Approval{}, nil
	}
	args := make([]any, 0, len(projectIDs))
	for _, id := range projectIDs {
		args = append(args, id)
	}
	return r.query(ctx, `SELECT `+approvalCols+` FROM approvals WHERE state = 'pending' AND project_id IN (?`+
		strings.Repeat(", ?", len(projectIDs)-1)+`) ORDER BY requested_at, rowid`, args...)
}

// CountPending counts the approvals waiting for a decision in the projects (KIN-158 Overview).
func (r *Repository) CountPending(ctx context.Context, projectIDs []string) (int, error) {
	if len(projectIDs) == 0 {
		return 0, nil
	}
	args := []any{}
	for _, id := range projectIDs {
		args = append(args, id)
	}
	var n int
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM approvals WHERE state = 'pending' AND project_id IN (?`+
		strings.Repeat(", ?", len(projectIDs)-1)+`)`, args...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting pending approvals: %w", err)
	}
	return n, nil
}

// RecentActivity lists the projects' approval requests and decisions since the given time (KIN-158 Overview),
// newest first by the time they happened (decided_at, else requested_at), at most limit; superseded ones are left out.
func (r *Repository) RecentActivity(ctx context.Context, projectIDs []string, since time.Time, limit int) ([]domain.Approval, error) {
	if len(projectIDs) == 0 {
		return []domain.Approval{}, nil
	}
	args := []any{}
	for _, id := range projectIDs {
		args = append(args, id)
	}
	args = append(args, ts(since), limit)
	return r.query(ctx, `SELECT `+approvalCols+` FROM approvals WHERE project_id IN (?`+strings.Repeat(", ?", len(projectIDs)-1)+`)
		AND state <> 'superseded' AND coalesce(decided_at, requested_at) >= ?
		ORDER BY coalesce(decided_at, requested_at) DESC, rowid DESC LIMIT ?`, args...)
}

// TaskTitles maps approval ids to their task's title (snapshotted at the request) in one query per batch, for the
// audit log's names (KIN-204); unknown ids are left out.
func (r *Repository) TaskTitles(ctx context.Context, ids []string) (map[string]string, error) {
	return db.Lookup(ctx, r.conn(ctx), "approvals", "id", "task_title", ids)
}
