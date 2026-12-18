package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var _ app.PlanningRepository = (*Repository)(nil)

const planningCols = `id, task_id, state, fence, used, runner_id, agent, model, session, session_runner, session_agent,
	feedback, result, context_json, wait_reason, wait_detail, not_before, lease_expires, reason, revision, created_by,
	created_at, updated_at, version, kind, message_id, usage_json, repository, files_json`

func scanPlanningRun(row scanner) (domain.PlanningRun, error) {
	var r domain.PlanningRun
	var ctxJSON, created, updated, usage, files string
	var notBefore, lease sql.NullString
	err := row.Scan(&r.ID, &r.TaskID, &r.State, &r.Fence, &r.Used, &r.RunnerID, &r.Agent, &r.Model, &r.Session,
		&r.SessionRunner, &r.SessionAgent, &r.Feedback, &r.Result, &ctxJSON, &r.WaitReason, &r.WaitDetail, &notBefore,
		&lease, &r.Reason, &r.Revision, &r.CreatedBy, &created, &updated, &r.Version, &r.Kind, &r.MessageID, &usage, &r.Repository, &files)
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.ErrNotFound
	}
	if err != nil {
		return r, fmt.Errorf("reading planning run: %w", err)
	}
	if err := json.Unmarshal([]byte(ctxJSON), &r.Context); err != nil {
		return r, fmt.Errorf("planning run %s context: %w", r.ID, err)
	}
	if err := json.Unmarshal([]byte(usage), &r.Usage); err != nil {
		return r, fmt.Errorf("planning run %s usage: %w", r.ID, err)
	}
	if err := json.Unmarshal([]byte(files), &r.Files); err != nil {
		return r, fmt.Errorf("planning run %s files: %w", r.ID, err)
	}
	if r.NotBefore, err = parseNullTS(notBefore); err == nil {
		if r.LeaseExpires, err = parseNullTS(lease); err == nil {
			if r.CreatedAt, err = parseTS(created); err == nil {
				r.UpdatedAt, err = parseTS(updated)
			}
		}
	}
	if err != nil {
		return r, fmt.Errorf("reading planning run %s: %w", r.ID, err)
	}
	return r, nil
}

func planningArgs(r *domain.PlanningRun) ([]any, error) {
	c, err := json.Marshal(r.Context)
	if err != nil {
		return nil, fmt.Errorf("encoding the planning context: %w", err)
	}
	u, err := json.Marshal(r.Usage)
	if err != nil {
		return nil, fmt.Errorf("encoding the planning usage: %w", err)
	}
	return []any{string(u), r.State, r.Fence, r.Used, r.RunnerID, r.Agent, r.Model, r.Session, r.SessionRunner, r.SessionAgent,
		r.Feedback, r.Result, string(c), r.WaitReason, r.WaitDetail, nullTS(r.NotBefore), nullTS(r.LeaseExpires),
		r.Reason, r.Revision}, nil
}

func filesJSON(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(ids) // strings: cannot fail
	return string(b)
}

// CreatePlanningRun inserts a run at version 1; domain.ErrConflict when the task already has an active run.
func (r *Repository) CreatePlanningRun(ctx context.Context, p *domain.PlanningRun) error {
	args, err := planningArgs(p)
	if err != nil {
		return err
	}
	kind := p.Kind
	if kind == "" {
		kind = domain.PlanningKindPlan
	}
	usage := args[0]
	args = append([]any{p.ID, p.TaskID}, args[1:]...)
	args = append(args, p.CreatedBy, ts(p.CreatedAt), ts(p.UpdatedAt), kind, p.MessageID, usage, p.Repository, filesJSON(p.Files))
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO planning_runs(`+planningCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)`, args...)
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", p.TaskID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating planning run: %w", err)
	}
	p.Version = 1
	return nil
}

// PlanningRun loads a run.
func (r *Repository) PlanningRun(ctx context.Context, id string) (domain.PlanningRun, error) {
	return scanPlanningRun(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+planningCols+" FROM planning_runs WHERE id = ?", id))
}

// LatestPlanningRun loads the task's newest run.
func (r *Repository) LatestPlanningRun(ctx context.Context, taskID string) (domain.PlanningRun, error) {
	return scanPlanningRun(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+planningCols+
		" FROM planning_runs WHERE task_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1", taskID))
}

// LatestPlanRun loads the task's newest run of kind plan (the planner, not a chat turn).
func (r *Repository) LatestPlanRun(ctx context.Context, taskID string) (domain.PlanningRun, error) {
	return scanPlanningRun(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+planningCols+
		" FROM planning_runs WHERE task_id = ? AND kind = 'plan' ORDER BY created_at DESC, rowid DESC LIMIT 1", taskID))
}

// LatestPlannedRun loads the newest run of kind plan that made a plan.
func (r *Repository) LatestPlannedRun(ctx context.Context, taskID string) (domain.PlanningRun, error) {
	return scanPlanningRun(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+planningCols+
		" FROM planning_runs WHERE task_id = ? AND kind = 'plan' AND state = ? ORDER BY created_at DESC, rowid DESC LIMIT 1",
		taskID, string(domain.PlanningSucceeded)))
}

// SavePlanningRun writes the run's mutable fields if its version is unchanged and increments the version.
func (r *Repository) SavePlanningRun(ctx context.Context, p *domain.PlanningRun) error {
	args, err := planningArgs(p)
	if err != nil {
		return err
	}
	args = append(args, p.Repository, filesJSON(p.Files), ts(p.UpdatedAt), p.ID, p.Version)
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE planning_runs SET usage_json = ?, state = ?, fence = ?, used = ?,
		runner_id = ?, agent = ?, model = ?, session = ?, session_runner = ?, session_agent = ?, feedback = ?, result = ?,
		context_json = ?, wait_reason = ?, wait_detail = ?, not_before = ?, lease_expires = ?, reason = ?, revision = ?,
		repository = ?, files_json = ?, updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`, args...)
	if err := oneRow(res, err, "saving planning run"); err != nil {
		return err
	}
	p.Version++
	return nil
}

// ActivePlanningRuns lists the runs that have not ended, oldest first.
func (r *Repository) ActivePlanningRuns(ctx context.Context) ([]app.StartEntry, error) {
	return r.startEntries(ctx, "listing planning runs", `SELECT p.id, `+cardPriority+`, coalesce(o.raised_since, p.created_at), o.pinned_at FROM planning_runs p
		JOIN tasks t ON t.id = p.task_id LEFT JOIN task_queue_order o ON o.task_id = t.id WHERE p.state IN ('PREPARING', 'QUEUED', 'RUNNING') ORDER BY p.created_at, p.rowid`)
}

// PlanningRunsHeldBy lists the RUNNING runs whose attempt the runner holds.
func (r *Repository) PlanningRunsHeldBy(ctx context.Context, runnerID string) ([]string, error) {
	return r.ids(ctx, "listing held planning runs", `SELECT id FROM planning_runs WHERE state = 'RUNNING' AND runner_id = ?
		ORDER BY created_at, rowid`, runnerID)
}

// StartsSince counts the planner runs and the retries (a person's plan revision) userID started in the project.
func (r *Repository) StartsSince(ctx context.Context, projectID, userID string, since time.Time) (time.Time, int, error) {
	var first sql.NullString
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT min(at), count(*) FROM (
		SELECT p.created_at AS at FROM planning_runs p JOIN tasks t ON t.id = p.task_id
		WHERE t.project_id = ?1 AND p.created_by = ?2 AND p.kind = 'plan' AND p.created_at >= ?3
		UNION ALL
		SELECT v.created_at FROM task_plan_revisions v JOIN tasks t ON t.id = v.task_id
		WHERE t.project_id = ?1 AND v.created_by = ?2 AND v.created_at >= ?3)`, projectID, userID, ts(since)).Scan(&first, &n)
	if err != nil || n == 0 {
		return time.Time{}, 0, err
	}
	at, err := time.Parse(tsFormat, first.String)
	return at, n, err
}

// PlanningRunsSince counts the project's runs created at or after since.
func (r *Repository) PlanningRunsSince(ctx context.Context, projectID string, since time.Time) (int, error) {
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT count(*) FROM planning_runs p JOIN tasks t ON t.id = p.task_id
		WHERE t.project_id = ? AND p.created_at >= ?`, projectID, ts(since)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting planning runs: %w", err)
	}
	return n, nil
}
