// Package sqlite stores the workflow context in SQLite. Every statement runs on db.Conn, so a use case's changes to
// a task, its plan revision and its execution commit together. Tasks and executions are saved whole with an
// optimistic version check.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// tsFormat has a fixed width, so stored timestamps compare correctly as text (lease sweeps).
const tsFormat = "2006-01-02T15:04:05.000000000Z07:00"

// Repository implements app.Repository.
type Repository struct{ db *sql.DB }

var _ app.Repository = (*Repository)(nil)

// New returns a repository on d.
func New(d *sql.DB) *Repository { return &Repository{db: d} }

func ts(t time.Time) string { return t.UTC().Format(tsFormat) }

func nullTS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func nullStr[T ~string](s T) any {
	if s == "" {
		return nil
	}
	return string(s)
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

type scanner interface{ Scan(dest ...any) error }

const taskCols = `id, project_id, title, youtrack_issue, state, block_reason, blocked_from, reason, plan_revision,
	created_by, created_at, updated_at, local_issue_id, blocked_at, version, repository, agent`

// taskSelect reads a task with its local card's key (KIN-242): the key "<KEY>-<n>" is derived from the tracker's
// card number and project key, both immutable once the card exists, so it is read, never stored with the task.
const taskSelect = taskCols + `, (SELECT s.key || '-' || i.number FROM tracker_issues i
	JOIN tracker_settings s ON s.project_id = i.project_id WHERE i.id = t.local_issue_id)`

func scanTask(row scanner) (domain.Task, error) {
	var t domain.Task
	var issue, blockReason, blockedFrom, createdBy, localIssue, blockedAt, localKey sql.NullString
	var created, updated string
	err := row.Scan(&t.ID, &t.ProjectID, &t.Title, &issue, &t.State, &blockReason, &blockedFrom, &t.Reason.Detail,
		&t.PlanRevision, &createdBy, &created, &updated, &localIssue, &blockedAt, &t.Version, &t.Repository, &t.Agent, &localKey)
	if errors.Is(err, sql.ErrNoRows) {
		return t, domain.ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("reading task: %w", err)
	}
	t.YouTrackIssue, t.CreatedBy, t.LocalIssueID = issue.String, createdBy.String, localIssue.String
	t.LocalIssueKey = localKey.String
	t.BlockReason, t.BlockedFrom = domain.WaitReason(blockReason.String), domain.TaskState(blockedFrom.String)
	t.Reason.Code = t.BlockReason
	if t.CreatedAt, err = parseTS(created); err == nil {
		t.UpdatedAt, err = parseTS(updated)
	}
	if err == nil && blockedAt.Valid {
		t.BlockedAt, err = parseTS(blockedAt.String)
	}
	if err != nil {
		return t, fmt.Errorf("reading task %s: %w", t.ID, err)
	}
	return t, nil
}

// blockedAt stores the time a task became BLOCKED (NULL when it is not).
func blockedAt(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return ts(t)
}

// CreateTask inserts a new task at version 1.
func (r *Repository) CreateTask(ctx context.Context, t *domain.Task) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO tasks(`+taskCols+`, description, request_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
		t.ID, t.ProjectID, t.Title, nullStr(t.YouTrackIssue), t.State, nullStr(t.BlockReason), nullStr(t.BlockedFrom),
		t.Reason.Detail, t.PlanRevision, nullStr(t.CreatedBy), ts(t.CreatedAt), ts(t.UpdatedAt), nullStr(t.LocalIssueID),
		blockedAt(t.BlockedAt), t.Repository, t.Agent, t.Description, nullStr(t.RequestKey))
	switch {
	case db.IsUniqueViolation(err) && (strings.Contains(err.Error(), "youtrack_issue") ||
		strings.Contains(err.Error(), "local_issue_id")):
		return app.ErrDuplicateIssue
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("project %s or creator: %w", t.ProjectID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating task: %w", err)
	}
	t.Version = 1
	return nil
}

// TaskByRequestKey finds the task the creator's submission with the key made in the project (KIN-397), however old;
// domain.ErrNotFound if there is none.
func (r *Repository) TaskByRequestKey(ctx context.Context, projectID, createdBy, key string) (domain.Task, error) {
	t, err := scanTask(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+taskSelect+
		" FROM tasks t WHERE project_id = ? AND created_by = ? AND request_key = ?", projectID, createdBy, key))
	t.RequestKey = key
	return t, err
}

// ForgetRequestKey lets go of the key of the task's submission: a key past its window may create anew (KIN-397).
func (r *Repository) ForgetRequestKey(ctx context.Context, taskID string) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, "UPDATE tasks SET request_key = NULL WHERE id = ?", taskID)
	if err != nil {
		return fmt.Errorf("forgetting the request key: %w", err)
	}
	return nil
}

// TaskByLocalIssue loads a local card's task (KIN-242).
func (r *Repository) TaskByLocalIssue(ctx context.Context, issueID string) (domain.Task, error) {
	return scanTask(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+taskSelect+" FROM tasks t WHERE local_issue_id = ?",
		issueID))
}

// UnlinkLocalIssue lets a finished task go of its card (a new task of the card takes it).
func (r *Repository) UnlinkLocalIssue(ctx context.Context, taskID string) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, "UPDATE tasks SET local_issue_id = NULL WHERE id = ?", taskID)
	if err := oneRow(res, err, "unlinking the card"); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.ErrNotFound
		}
		return err
	}
	return nil
}

// TaskDescription reads what the person asked for (KIN-368): apart from the task, because lists do not show it.
func (r *Repository) TaskDescription(ctx context.Context, id string) (string, error) {
	var s string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT description FROM tasks WHERE id = ?", id).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reading the description of task %s: %w", id, err)
	}
	return s, nil
}

// Task loads a task.
func (r *Repository) Task(ctx context.Context, id string) (domain.Task, error) {
	return scanTask(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+taskSelect+" FROM tasks t WHERE id = ?", id))
}

// TaskByIssue loads the project's task for a YouTrack issue.
func (r *Repository) TaskByIssue(ctx context.Context, projectID, youtrackIssue string) (domain.Task, error) {
	return scanTask(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+taskSelect+
		" FROM tasks t WHERE project_id = ? AND youtrack_issue = ? AND issue_released = 0", projectID, youtrackIssue))
}

// ReleaseIssue lets a finished task go of its YouTrack issue (a new task of the issue takes it); it still names the issue.
func (r *Repository) ReleaseIssue(ctx context.Context, taskID string) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, "UPDATE tasks SET issue_released = 1 WHERE id = ?", taskID)
	if err := oneRow(res, err, "releasing the issue"); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.ErrNotFound
		}
		return err
	}
	return nil
}

// SaveTask writes the task's mutable fields if its version is unchanged and increments the version.
func (r *Repository) SaveTask(ctx context.Context, t *domain.Task) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE tasks SET title = ?, state = ?, block_reason = ?, blocked_from = ?,
		reason = ?, plan_revision = ?, updated_at = ?, blocked_at = ?, repository = ?, agent = ?, version = version + 1 WHERE id = ? AND version = ?`,
		t.Title, t.State, nullStr(t.BlockReason), nullStr(t.BlockedFrom), t.Reason.Detail, t.PlanRevision,
		ts(t.UpdatedAt), blockedAt(t.BlockedAt), t.Repository, t.Agent, t.ID, t.Version)
	if err := oneRow(res, err, "saving task"); err != nil {
		return err
	}
	t.Version++
	return nil
}

func oneRow(res sql.Result, err error, op string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}

// CreateRevision inserts an immutable plan revision with its canonical JSON.
func (r *Repository) CreateRevision(ctx context.Context, rev domain.PlanRevision) error {
	c, err := rev.Plan().CanonicalJSON()
	if err != nil {
		return err
	}
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO task_plan_revisions(task_id, revision, plan_json,
		plan_hash, risk, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rev.TaskID(), rev.Number(), string(c), rev.Hash(), rev.Risk(), rev.CreatedBy(), ts(rev.CreatedAt()))
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", rev.TaskID(), domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating plan revision: %w", err)
	}
	return nil
}

// Revision loads a plan revision and verifies its hash.
func (r *Repository) Revision(ctx context.Context, taskID string, number int) (domain.PlanRevision, error) {
	var planJSON, hash, risk, by, created string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT plan_json, plan_hash, risk, created_by, created_at
		FROM task_plan_revisions WHERE task_id = ? AND revision = ?`, taskID, number).
		Scan(&planJSON, &hash, &risk, &by, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.PlanRevision{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.PlanRevision{}, fmt.Errorf("reading plan revision: %w", err)
	}
	at, err := parseTS(created)
	if err != nil {
		return domain.PlanRevision{}, fmt.Errorf("reading plan revision: %w", err)
	}
	return domain.RestorePlanRevision(taskID, number, []byte(planJSON), hash, domain.Risk(risk), by, at)
}

// CreateExecution inserts the execution with its steps at version 1; domain.ErrConflict if the task already has a
// running execution.
func (r *Repository) CreateExecution(ctx context.Context, e *domain.Execution) error {
	c := db.Conn(ctx, r.db)
	_, err := c.ExecContext(ctx, `INSERT INTO executions(id, task_id, plan_revision, plan_hash, state, max_parallel,
		reason, created_at, finished_at, version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		e.ID, e.TaskID, e.PlanRevision, e.PlanHash, e.State, e.MaxParallel, e.Reason, ts(e.CreatedAt), nullTS(e.FinishedAt))
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("plan revision %s/%d: %w", e.TaskID, e.PlanRevision, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating execution: %w", err)
	}
	for i, s := range e.Steps {
		deps, err := json.Marshal(s.DependsOn)
		if err != nil {
			return fmt.Errorf("encoding dependencies: %w", err)
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO workflow_steps(id, execution_id, position, step_key, title,
			repository, depends_on, state, wait_reason, reason, fence, runner_id, lease_expires_at, agent, model)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			s.ID, e.ID, i, s.Key, s.Title, s.Repository, string(deps), s.State, nullStr(s.WaitReason), s.Reason,
			s.Fence, nullStr(s.RunnerID), nullTS(s.LeaseExpiresAt), s.Agent, s.Model); err != nil {
			return fmt.Errorf("creating step %s: %w", s.Key, err)
		}
		if len(s.Attempts) > 0 {
			return errors.New("creating execution: a new execution has no attempts")
		}
	}
	e.Version = 1
	return nil
}

const execCols = "id, task_id, plan_revision, plan_hash, state, max_parallel, reason, created_at, finished_at, version"

// Execution loads an execution with its steps and attempts.
func (r *Repository) Execution(ctx context.Context, id string) (domain.Execution, error) {
	return r.loadExecution(ctx, "SELECT "+execCols+" FROM executions WHERE id = ?", id)
}

// ExecutionByStep loads the execution that owns the step.
func (r *Repository) ExecutionByStep(ctx context.Context, stepID string) (domain.Execution, error) {
	return r.loadExecution(ctx, "SELECT "+execCols+` FROM executions
		WHERE id = (SELECT execution_id FROM workflow_steps WHERE id = ?)`, stepID)
}

// RunningExecution loads the task's running execution.
func (r *Repository) RunningExecution(ctx context.Context, taskID string) (domain.Execution, error) {
	return r.loadExecution(ctx, "SELECT "+execCols+" FROM executions WHERE task_id = ? AND state = 'RUNNING'", taskID)
}

func (r *Repository) loadExecution(ctx context.Context, q string, arg string) (domain.Execution, error) {
	c := db.Conn(ctx, r.db)
	var e domain.Execution
	var created string
	var finished sql.NullString
	err := c.QueryRowContext(ctx, q, arg).Scan(&e.ID, &e.TaskID, &e.PlanRevision, &e.PlanHash, &e.State,
		&e.MaxParallel, &e.Reason, &created, &finished, &e.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return e, domain.ErrNotFound
	}
	if err != nil {
		return e, fmt.Errorf("reading execution: %w", err)
	}
	if e.CreatedAt, err = parseTS(created); err == nil {
		e.FinishedAt, err = parseNullTS(finished)
	}
	if err != nil {
		return e, fmt.Errorf("reading execution %s: %w", e.ID, err)
	}
	if e.Steps, err = r.steps(ctx, c, e.ID); err != nil {
		return e, err
	}
	return e, nil
}

const stepCols = `id, step_key, title, repository, depends_on, state, wait_reason, reason, fence, runner_id,
	lease_expires_at, agent, model, wait_until, review, phase, review_round, pinned_runner, test_command, attempt_base,
	network_holds, ci_round, ci_feedback, conflict_round, resolving, resolve_from, conflicts, conflict_stop,
	conflict_allowed, conflict_beyond, resolved, bypass, rework_round, rework_feedback`

// scanStep reads stepCols after the leading columns lead (attempts are not read).
func scanStep(row scanner, lead ...any) (domain.Step, error) {
	var s domain.Step
	var deps, conflicts, resolved string
	var wait, runner, lease, until sql.NullString
	if err := row.Scan(append(lead, &s.ID, &s.Key, &s.Title, &s.Repository, &deps, &s.State, &wait, &s.Reason, &s.Fence,
		&runner, &lease, &s.Agent, &s.Model, &until, &s.Review, &s.Phase, &s.Round, &s.PinnedRunner, &s.TestCommand, &s.AttemptBase,
		&s.NetworkHolds, &s.CIRound, &s.CIFeedback, &s.ConflictRound, &s.Resolving, &s.ResolveFrom, &conflicts,
		&s.ConflictStop, &s.ConflictAllowed, &s.ConflictBeyond, &resolved, &s.Bypass, &s.ReworkRound, &s.ReworkFeedback)...); err != nil {
		return s, fmt.Errorf("reading step: %w", err)
	}
	if err := json.Unmarshal([]byte(deps), &s.DependsOn); err != nil {
		return s, fmt.Errorf("reading step %s dependencies: %w", s.ID, err)
	}
	if err := json.Unmarshal([]byte(conflicts), &s.Conflicts); err != nil {
		return s, fmt.Errorf("reading step %s conflicts: %w", s.ID, err)
	}
	if resolved != "" {
		s.Resolved = &domain.ResolvedWork{}
		if err := json.Unmarshal([]byte(resolved), s.Resolved); err != nil {
			return s, fmt.Errorf("reading step %s resolution: %w", s.ID, err)
		}
	}
	s.WaitReason, s.RunnerID = domain.WaitReason(wait.String), runner.String
	var err error
	if s.LeaseExpiresAt, err = parseNullTS(lease); err != nil {
		return s, fmt.Errorf("reading step %s: %w", s.ID, err)
	}
	if s.WaitUntil, err = parseNullTS(until); err != nil {
		return s, fmt.Errorf("reading step %s: %w", s.ID, err)
	}
	return s, nil
}

func (r *Repository) steps(ctx context.Context, c db.Executor, execID string) ([]domain.Step, error) {
	rows, err := c.QueryContext(ctx, `SELECT `+stepCols+` FROM workflow_steps WHERE execution_id = ? ORDER BY position`, execID)
	if err != nil {
		return nil, fmt.Errorf("reading steps: %w", err)
	}
	defer rows.Close()
	var steps []domain.Step
	index := map[string]int{}
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		index[s.ID] = len(steps)
		steps = append(steps, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading steps: %w", err)
	}
	arows, err := c.QueryContext(ctx, `SELECT a.step_id, `+attemptCols+` FROM step_attempts a
		JOIN workflow_steps s ON s.id = a.step_id WHERE s.execution_id = ? ORDER BY a.step_id, a.number`, execID)
	if err != nil {
		return nil, fmt.Errorf("reading attempts: %w", err)
	}
	defer arows.Close()
	for arows.Next() {
		var stepID string
		a, err := scanAttempt(arows, &stepID)
		if err != nil {
			return nil, err
		}
		if i, ok := index[stepID]; ok {
			steps[i].Attempts = append(steps[i].Attempts, a)
		}
	}
	if err := arows.Err(); err != nil {
		return nil, fmt.Errorf("reading attempts: %w", err)
	}
	return steps, nil
}

// SaveExecution writes the execution, its steps and attempts if its version is unchanged and increments the version.
func (r *Repository) SaveExecution(ctx context.Context, e *domain.Execution) error {
	c := db.Conn(ctx, r.db)
	// A plan revision applied to the running execution (KIN-534) changes plan_revision, plan_hash and max_parallel,
	// adds steps and retitles PENDING ones; the check is one read, so the hot path stays cheap.
	var stored int
	if err := c.QueryRowContext(ctx, `SELECT plan_revision FROM executions WHERE id = ?`, e.ID).Scan(&stored); err != nil {
		return fmt.Errorf("saving execution: %w", err)
	}
	revised := stored != e.PlanRevision
	res, err := c.ExecContext(ctx, `UPDATE executions SET state = ?, reason = ?, finished_at = ?, plan_revision = ?,
		plan_hash = ?, max_parallel = ?, version = version + 1 WHERE id = ? AND version = ?`,
		e.State, e.Reason, nullTS(e.FinishedAt), e.PlanRevision, e.PlanHash, e.MaxParallel, e.ID, e.Version)
	if err := oneRow(res, err, "saving execution"); err != nil {
		return err
	}
	for i, s := range e.Steps {
		if revised {
			if err := r.reviseStep(ctx, c, e.ID, i, s); err != nil {
				return err
			}
		}
		res, err := c.ExecContext(ctx, `UPDATE workflow_steps SET state = ?, wait_reason = ?, reason = ?, fence = ?,
			runner_id = ?, lease_expires_at = ?, agent = ?, model = ?, wait_until = ?, review = ?, phase = ?, review_round = ?,
			pinned_runner = ?, test_command = ?, attempt_base = ?, network_holds = ?, ci_round = ?, ci_feedback = ?,
			conflict_round = ?, resolving = ?, resolve_from = ?, conflicts = ?, conflict_stop = ?, conflict_allowed = ?,
			conflict_beyond = ?, resolved = ?, bypass = ?, rework_round = ?, rework_feedback = ?
			WHERE id = ? AND execution_id = ?`,
			s.State, nullStr(s.WaitReason), s.Reason, s.Fence, nullStr(s.RunnerID), nullTS(s.LeaseExpiresAt), s.Agent,
			s.Model, nullTS(s.WaitUntil), s.Review, s.Phase, s.Round, s.PinnedRunner, s.TestCommand, s.AttemptBase,
			s.NetworkHolds, s.CIRound, s.CIFeedback, s.ConflictRound, s.Resolving, s.ResolveFrom, jsonList(s.Conflicts),
			s.ConflictStop, s.ConflictAllowed, s.ConflictBeyond, resolvedJSON(s.Resolved), s.Bypass, s.ReworkRound, s.ReworkFeedback, s.ID, e.ID)
		if err := oneRow(res, err, "saving step "+s.Key); err != nil {
			return err
		}
		for _, a := range s.Attempts {
			tests, files, err := attemptJSON(a)
			if err != nil {
				return err
			}
			rules, err := rulesJSON(a.Report)
			if err != nil {
				return err
			}
			decision, err := decisionJSON(a.Decision)
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, `INSERT INTO step_attempts(step_id, number, runner_id, fence, state, error,
				started_at, finished_at, agent, work_started_at, work_ended_at, work_incomplete, agent_session, agent_model,
				agent_version, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, turns,
				role, review_round, agent_result, test_command, tests, base_sha, head_sha, files, files_total, pushed_branch,
				merged_into, unresolved, agent_rules, decision, decision_error)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(step_id, number) DO UPDATE SET state = excluded.state, error = excluded.error,
				finished_at = excluded.finished_at, agent = excluded.agent,
				agent_session = excluded.agent_session, agent_model = excluded.agent_model,
				agent_version = excluded.agent_version, input_tokens = excluded.input_tokens,
				output_tokens = excluded.output_tokens, cache_read_tokens = excluded.cache_read_tokens,
				cache_write_tokens = excluded.cache_write_tokens, cost_usd = excluded.cost_usd, turns = excluded.turns,
				agent_result = excluded.agent_result, tests = excluded.tests, base_sha = excluded.base_sha,
				head_sha = excluded.head_sha, files = excluded.files, files_total = excluded.files_total,
				pushed_branch = excluded.pushed_branch, merged_into = excluded.merged_into,
				unresolved = excluded.unresolved, agent_rules = excluded.agent_rules,
				decision = excluded.decision, decision_error = excluded.decision_error,
				work_started_at = coalesce(work_started_at, excluded.work_started_at),
				work_ended_at = coalesce(work_ended_at, excluded.work_ended_at),
				work_incomplete = max(work_incomplete, excluded.work_incomplete)`,
				s.ID, a.Number, a.RunnerID, a.Fence, a.State, a.Error, ts(a.StartedAt), nullTS(a.FinishedAt), a.Agent,
				nullTS(a.WorkStart), nullTS(a.WorkEnd), a.WorkIncomplete, a.Report.Session, a.Report.Model, a.Report.Version,
				max(a.Report.Usage.InputTokens, 0), max(a.Report.Usage.OutputTokens, 0), max(a.Report.Usage.CacheReadTokens, 0),
				max(a.Report.Usage.CacheWriteTokens, 0), max(a.Report.Usage.CostUSD, 0), max(a.Report.Usage.Turns, 0),
				a.Role, a.Round, a.Report.Result, a.TestCommand, tests, a.BaseSHA, a.HeadSHA, files, max(a.FilesTotal, 0), a.PushedBranch,
				a.MergedInto, jsonList(a.Unresolved), rules, decision, a.DecisionError); err != nil {
				return fmt.Errorf("saving attempt %d of step %s: %w", a.Number, s.Key, err)
			}
		}
	}
	if err := refreshAgentTime(ctx, c, e.TaskID); err != nil {
		return err
	}
	e.Version++
	return nil
}

// ExpiredLeaseExecutions lists running executions with a step lease that ran out at now.
func (r *Repository) ExpiredLeaseExecutions(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT DISTINCT s.execution_id FROM workflow_steps s
		JOIN executions e ON e.id = s.execution_id
		WHERE e.state = 'RUNNING' AND s.lease_expires_at IS NOT NULL AND s.lease_expires_at <= ?
		ORDER BY s.execution_id`, ts(now))
	if err != nil {
		return nil, fmt.Errorf("listing expired leases: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("listing expired leases: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *Repository) ids(ctx context.Context, op, q string, args ...any) ([]string, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RunningExecutions lists the ids of every running execution, oldest first.
func (r *Repository) RunningExecutions(ctx context.Context) ([]string, error) {
	return r.ids(ctx, "listing running executions",
		`SELECT id FROM executions WHERE state = 'RUNNING' ORDER BY created_at, id`)
}

// cardPriority is the priority of the card of task t; ” without a local card (it queues as normal, KIN-251). A
// project switched to YouTrack keeps its cards, but they no longer order its work.
const cardPriority = `coalesce((SELECT i.priority FROM tracker_issues i
	JOIN tracker_settings s ON s.project_id = i.project_id AND s.provider = 'local' WHERE i.id = t.local_issue_id), '')`

// ExecutionQueue implements app.Repository.
func (r *Repository) ExecutionQueue(ctx context.Context) ([]app.StartEntry, error) {
	return r.startEntries(ctx, "listing running executions", `SELECT e.id, `+cardPriority+`, coalesce(o.raised_since, e.created_at), o.pinned_at FROM executions e
		JOIN tasks t ON t.id = e.task_id LEFT JOIN task_queue_order o ON o.task_id = t.id WHERE e.state = 'RUNNING' ORDER BY e.created_at, e.id`)
}

// ReadyQueue implements app.Repository.
func (r *Repository) ReadyQueue(ctx context.Context) ([]app.StartEntry, error) {
	return r.startEntries(ctx, "listing ready tasks", `SELECT t.id, `+cardPriority+`, coalesce(o.raised_since, t.created_at), o.pinned_at FROM tasks t
		LEFT JOIN task_queue_order o ON o.task_id = t.id WHERE t.state = 'READY' ORDER BY t.created_at, t.id`)
}

// startEntries reads (id, priority, arrival, pinned_at) rows.
func (r *Repository) startEntries(ctx context.Context, op, q string) ([]app.StartEntry, error) {
	var out []app.StartEntry
	err := each(ctx, db.Conn(ctx, r.db), q, func(rows *sql.Rows) error {
		var e app.StartEntry
		var created string
		var pinned sql.NullString
		if err := rows.Scan(&e.ID, &e.Priority, &created, &pinned); err != nil {
			return err
		}
		var err error
		if e.Since, err = parseTS(created); err != nil {
			return fmt.Errorf("%s: %w", e.ID, err)
		}
		if pinned.Valid {
			if e.Pinned, err = parseTS(pinned.String); err != nil {
				return fmt.Errorf("%s: %w", e.ID, err)
			}
		}
		out = append(out, e)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return out, nil
}

// TasksInState lists the ids of the tasks in state, oldest first.
func (r *Repository) TasksInState(ctx context.Context, state domain.TaskState) ([]string, error) {
	return r.ids(ctx, "listing tasks by state", `SELECT id FROM tasks WHERE state = ? ORDER BY created_at, id`, state)
}

// ExecutionsHeldBy lists the running executions with a step whose current claim (or unknown attempt) is the
// runner's.
func (r *Repository) ExecutionsHeldBy(ctx context.Context, runnerID string) ([]string, error) {
	return r.ids(ctx, "listing executions held by a runner", `SELECT DISTINCT e.id FROM executions e
		JOIN workflow_steps s ON s.execution_id = e.id
		WHERE e.state = 'RUNNING' AND s.runner_id = ? ORDER BY e.id`, runnerID)
}

// ExecutionsPinnedTo implements app.Repo (KIN-106).
func (r *Repository) ExecutionsPinnedTo(ctx context.Context, runnerID string) ([]string, error) {
	return r.ids(ctx, "listing executions pinned to a runner", `SELECT DISTINCT e.id FROM executions e
		JOIN workflow_steps s ON s.execution_id = e.id
		WHERE e.state = 'RUNNING' AND s.pinned_runner = ? AND s.pinned_runner != '' ORDER BY e.id`, runnerID)
}

// RepositoriesInUseBy lists the repositories ("owner/name") of running executions with a step the runner holds,
// held or pinned (KIN-168): their work branches may live only in that runner's mirrors, so a prune keeps them.
func (r *Repository) RepositoriesInUseBy(ctx context.Context, runnerID string) ([]string, error) {
	return r.ids(ctx, "listing repositories in use by a runner", `SELECT DISTINCT s.repository FROM workflow_steps s
		JOIN executions e ON e.id = s.execution_id
		WHERE e.state = 'RUNNING' AND (s.runner_id = ? OR s.pinned_runner = ?) ORDER BY 1`, runnerID, runnerID)
}

// RunnersWithWork implements app.Repo (KIN-118): runners holding a step of a running execution (as HeldSteps
// counts them) or pinned by one of its unfinished steps.
func (r *Repository) RunnersWithWork(ctx context.Context) ([]string, error) {
	return r.ids(ctx, "listing runners with work", `SELECT s.runner_id FROM workflow_steps s
		JOIN executions e ON e.id = s.execution_id
		WHERE e.state = 'RUNNING' AND s.runner_id IS NOT NULL AND s.runner_id != '' AND (s.state IN ('CLAIMED', 'RUNNING')
			OR s.state = 'WAITING' AND (SELECT a.state FROM step_attempts a WHERE a.step_id = s.id
				ORDER BY a.number DESC LIMIT 1) = 'UNKNOWN')
		UNION
		SELECT s.pinned_runner FROM workflow_steps s
		JOIN executions e ON e.id = s.execution_id
		WHERE e.state = 'RUNNING' AND s.pinned_runner IS NOT NULL AND s.pinned_runner != ''
			AND s.state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED')
		ORDER BY 1`)
}

// HeldSteps counts, per runner, the steps of running executions it holds: CLAIMED, RUNNING, or WAITING on a last
// attempt whose outcome is UNKNOWN (domain.Step.Holding).
func (r *Repository) HeldSteps(ctx context.Context) (map[string]int, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT s.runner_id, COUNT(*) FROM workflow_steps s
		JOIN executions e ON e.id = s.execution_id
		WHERE e.state = 'RUNNING' AND s.runner_id IS NOT NULL AND s.runner_id != '' AND (s.state IN ('CLAIMED', 'RUNNING')
			OR s.state = 'WAITING' AND (SELECT a.state FROM step_attempts a WHERE a.step_id = s.id
				ORDER BY a.number DESC LIMIT 1) = 'UNKNOWN')
		GROUP BY s.runner_id`)
	if err != nil {
		return nil, fmt.Errorf("counting held steps: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("counting held steps: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// RecentFailures counts, per runner, the attempts that FAILED since (by their end) or were lost (UNKNOWN, by their
// start: a lost attempt has no end) — the scheduler's failure penalty (KIN-76). The partial index
// step_attempts_failures (migration 0040) keeps it off the full attempt history.
func (r *Repository) RecentFailures(ctx context.Context, since time.Time) (map[string]int, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT runner_id, COUNT(*) FROM step_attempts
		WHERE state IN ('FAILED', 'UNKNOWN') AND coalesce(finished_at, started_at) >= ?
		GROUP BY runner_id`, ts(since))
	if err != nil {
		return nil, fmt.Errorf("counting recent failures: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("counting recent failures: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// taskWhere is the WHERE clause (on tasks aliased t) and arguments for f; ok is false when f selects nothing.
func taskWhere(f app.TaskFilter) (string, []any, bool) {
	if len(f.ProjectIDs) == 0 && len(f.TaskIDs) == 0 && len(f.LocalIssueIDs) == 0 {
		return "", nil, false
	}
	var conds []string
	var args []any
	in := func(col string, vals []string) {
		if len(vals) == 0 {
			return
		}
		conds = append(conds, col+" IN (?"+strings.Repeat(", ?", len(vals)-1)+")")
		for _, v := range vals {
			args = append(args, v)
		}
	}
	in("t.project_id", f.ProjectIDs)
	if len(f.TaskIDs) > 0 { // one parameter whatever their number: a group of the list names thousands (KIN-627)
		ids, _ := json.Marshal(f.TaskIDs) // a slice of strings always encodes
		conds = append(conds, "t.id IN (SELECT value FROM json_each(?))")
		args = append(args, string(ids))
	}
	in("t.local_issue_id", f.LocalIssueIDs)
	states := make([]string, 0, len(f.States))
	for _, st := range f.States {
		states = append(states, string(st))
	}
	in("t.state", states)
	if f.OfYouTrack {
		conds = append(conds, "t.youtrack_issue IS NOT NULL")
	}
	return strings.Join(conds, " AND "), args, true
}

// ListTasks returns the tasks f selects, newest first, at most limit.
func (r *Repository) ListTasks(ctx context.Context, f app.TaskFilter, limit int) ([]domain.Task, error) {
	where, args, ok := taskWhere(f)
	if !ok {
		return nil, nil
	}
	if c := f.Before; c != nil {
		where += " AND (t.created_at, t.id) < (?, ?)"
		args = append(args, ts(c.CreatedAt), c.ID)
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, "SELECT "+taskSelect+" FROM tasks t WHERE "+where+
		" ORDER BY created_at DESC, id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("listing tasks: %w", err)
	}
	defer rows.Close()
	var out []domain.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const attemptCols = `a.number, a.runner_id, a.fence, a.state, a.error, a.started_at, a.finished_at, a.agent,
	a.work_started_at, a.work_ended_at, a.work_incomplete, a.agent_session, a.agent_model, a.agent_version,
	a.input_tokens, a.output_tokens, a.cache_read_tokens, a.cache_write_tokens, a.cost_usd, a.turns, a.role,
	a.review_round, a.agent_result, a.test_command, a.tests, a.base_sha, a.head_sha, a.files, a.files_total,
	a.pushed_branch, a.merged_into, a.unresolved, a.agent_rules, a.decision, a.decision_error`

func scanAttempt(row scanner, key *string) (domain.Attempt, error) {
	var a domain.Attempt
	var started string
	var finished, workStart, workEnd, tests sql.NullString
	var files, unresolved, rules, decision string
	if err := row.Scan(key, &a.Number, &a.RunnerID, &a.Fence, &a.State, &a.Error, &started, &finished, &a.Agent,
		&workStart, &workEnd, &a.WorkIncomplete, &a.Report.Session, &a.Report.Model, &a.Report.Version,
		&a.Report.Usage.InputTokens, &a.Report.Usage.OutputTokens, &a.Report.Usage.CacheReadTokens,
		&a.Report.Usage.CacheWriteTokens, &a.Report.Usage.CostUSD, &a.Report.Usage.Turns, &a.Role, &a.Round,
		&a.Report.Result, &a.TestCommand, &tests, &a.BaseSHA, &a.HeadSHA, &files, &a.FilesTotal, &a.PushedBranch,
		&a.MergedInto, &unresolved, &rules, &decision, &a.DecisionError); err != nil {
		return a, fmt.Errorf("reading attempt: %w", err)
	}
	if decision != "" { // KIN-480
		a.Decision = &domain.DecisionRequest{}
		if err := json.Unmarshal([]byte(decision), a.Decision); err != nil {
			return a, fmt.Errorf("reading attempt %d decision request: %w", a.Number, err)
		}
	}
	if err := readRules(rules, &a.Report); err != nil {
		return a, fmt.Errorf("reading attempt %d rule files: %w", a.Number, err)
	}
	if err := json.Unmarshal([]byte(unresolved), &a.Unresolved); err != nil {
		return a, fmt.Errorf("reading attempt %d unresolved paths: %w", a.Number, err)
	}
	if tests.Valid {
		a.Tests = &domain.TestRun{}
		if err := json.Unmarshal([]byte(tests.String), a.Tests); err != nil {
			return a, fmt.Errorf("reading attempt %d tests: %w", a.Number, err)
		}
	}
	if err := json.Unmarshal([]byte(files), &a.Files); err != nil {
		return a, fmt.Errorf("reading attempt %d files: %w", a.Number, err)
	}
	var err error
	if a.StartedAt, err = parseTS(started); err == nil {
		if a.FinishedAt, err = parseNullTS(finished); err == nil {
			if a.WorkStart, err = parseNullTS(workStart); err == nil {
				a.WorkEnd, err = parseNullTS(workEnd)
			}
		}
	}
	if err != nil {
		return a, fmt.Errorf("reading attempt %d: %w", a.Number, err)
	}
	return a, nil
}

// EachAttempt streams the attempts of every execution of the tasks f selects (rows are not buffered).
func (r *Repository) EachAttempt(ctx context.Context, f app.TaskFilter, fn func(taskID string, a domain.Attempt) error) error {
	where, args, ok := taskWhere(f)
	if !ok {
		return nil
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT t.id, `+attemptCols+` FROM tasks t
		JOIN executions e ON e.task_id = t.id JOIN workflow_steps s ON s.execution_id = e.id
		JOIN step_attempts a ON a.step_id = s.id WHERE `+where, args...)
	if err != nil {
		return fmt.Errorf("reading agent time: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var taskID string
		a, err := scanAttempt(rows, &taskID)
		if err != nil {
			return err
		}
		if err := fn(taskID, a); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ExecutionSpans returns, per task with executions, its first execution's start and its last one's end (nil
// while one runs). Timestamps have a fixed width, so MIN/MAX compare them correctly as text.
func (r *Repository) ExecutionSpans(ctx context.Context, taskIDs []string) (map[string]app.ExecutionSpan, error) {
	out := map[string]app.ExecutionSpan{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(taskIDs))
	for _, id := range taskIDs {
		args = append(args, id)
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT task_id, min(created_at),
		CASE WHEN sum(finished_at IS NULL) > 0 THEN NULL ELSE max(finished_at) END
		FROM executions WHERE task_id IN (?`+strings.Repeat(", ?", len(taskIDs)-1)+`) GROUP BY task_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading execution spans: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, start string
		var end sql.NullString
		if err := rows.Scan(&id, &start, &end); err != nil {
			return nil, fmt.Errorf("reading execution spans: %w", err)
		}
		var sp app.ExecutionSpan
		if sp.Start, err = parseTS(start); err == nil {
			sp.End, err = parseNullTS(end)
		}
		if err != nil {
			return nil, fmt.Errorf("reading execution span of %s: %w", id, err)
		}
		out[id] = sp
	}
	return out, rows.Err()
}

// LatestExecution loads the task's most recent execution.
func (r *Repository) LatestExecution(ctx context.Context, taskID string) (domain.Execution, error) {
	return r.loadExecution(ctx, "SELECT "+execCols+
		" FROM executions WHERE task_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1", taskID)
}

// ActiveSteps counts the steps claimed by or running on a runner (KIN-41: what maintenance mode drains).
func (r *Repository) ActiveSteps(ctx context.Context) (int, error) {
	var n int
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx,
		`SELECT count(*) FROM workflow_steps WHERE state IN ('CLAIMED', 'RUNNING')`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting active steps: %w", err)
	}
	return n, nil
}

// attemptJSON encodes the attempt's test evidence (NULL: none) and changed files.
// resolvedJSON encodes a step's resolution account ("" for none).
func resolvedJSON(r *domain.ResolvedWork) string {
	if r == nil {
		return ""
	}
	b, _ := json.Marshal(r) // plain fields always encode
	return string(b)
}

// jsonList encodes a list of strings as a JSON array (nil as []).
func jsonList(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l) // a []string always encodes
	return string(b)
}

func attemptJSON(a domain.Attempt) (sql.NullString, string, error) {
	var tests sql.NullString
	if a.Tests != nil {
		b, err := json.Marshal(a.Tests)
		if err != nil {
			return tests, "", fmt.Errorf("encoding test evidence: %w", err)
		}
		tests = sql.NullString{String: string(b), Valid: true}
	}
	files := a.Files
	if files == nil {
		files = []string{}
	}
	b, err := json.Marshal(files)
	if err != nil {
		return tests, "", fmt.Errorf("encoding changed files: %w", err)
	}
	return tests, string(b), nil
}

// storedRules is the agent_rules column (KIN-437).
type storedRules struct {
	Files []storedRuleFile `json:"files,omitempty"`
	More  int              `json:"more,omitempty"`
}

type storedRuleFile struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	Status string `json:"status,omitempty"`
}

func rulesJSON(r domain.AgentReport) (string, error) {
	if len(r.Rules) == 0 && r.RulesMore == 0 {
		return "", nil
	}
	s := storedRules{More: r.RulesMore}
	for _, f := range r.Rules {
		s.Files = append(s.Files, storedRuleFile(f))
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("encoding rule files: %w", err)
	}
	return string(b), nil
}

func readRules(col string, r *domain.AgentReport) error {
	if col == "" {
		return nil
	}
	var s storedRules
	if err := json.Unmarshal([]byte(col), &s); err != nil {
		return err
	}
	for _, f := range s.Files {
		r.Rules = append(r.Rules, domain.RuleFile(f))
	}
	r.RulesMore = s.More
	return nil
}

// SaveArtifact implements app.ChangeSets (KIN-36).
func (r *Repository) SaveArtifact(ctx context.Context, a domain.GitArtifact) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO change_set_artifacts(execution_id, repository, branch,
		task_id, step_id, base_sha, head_sha, state, pr_number, pr_url, pr_base, error, ci_state, ci_head_sha, ci_detail,
		ci_no_checks_since, ci_waived_head, ci_waived_by_policy, merge_state, merge_sha, merge_error, merge_cause,
		merged_head, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(execution_id, repository, branch) DO UPDATE SET step_id = excluded.step_id,
		base_sha = excluded.base_sha, head_sha = excluded.head_sha, state = excluded.state, pr_number = excluded.pr_number,
		pr_url = excluded.pr_url, pr_base = excluded.pr_base, error = excluded.error, ci_state = excluded.ci_state,
		ci_head_sha = excluded.ci_head_sha, ci_detail = excluded.ci_detail,
		ci_no_checks_since = excluded.ci_no_checks_since, ci_waived_head = excluded.ci_waived_head,
		ci_waived_by_policy = excluded.ci_waived_by_policy,
		merge_state = excluded.merge_state,
		merge_sha = excluded.merge_sha, merge_error = excluded.merge_error, merge_cause = excluded.merge_cause,
		merged_head = excluded.merged_head,
		updated_at = excluded.updated_at`,
		a.ExecutionID, a.Repository, a.Branch, a.TaskID, a.StepID, a.BaseSHA, a.HeadSHA, a.State, max(a.PRNumber, 0),
		a.PRURL, a.PRBase, a.Error, a.CI, a.CIHeadSHA, a.CIDetail, optTS(a.NoChecksSince), a.CIWaivedHead, a.CIWaivedByPolicy,
		a.Merge, a.MergeSHA, a.MergeError, a.MergeCause, a.MergedHead, ts(a.CreatedAt),
		ts(a.UpdatedAt))
	if err != nil {
		return fmt.Errorf("saving the change set artifact: %w", err)
	}
	return nil
}

const artifactCols = `execution_id, repository, branch, task_id, step_id, base_sha, head_sha, state, pr_number, pr_url,
	pr_base, error, ci_state, ci_head_sha, ci_detail, ci_no_checks_since, ci_waived_head, ci_waived_by_policy, merge_state,
	merge_sha, merge_error, merge_cause, merged_head, created_at, updated_at`

func scanArtifact(row scanner) (domain.GitArtifact, error) {
	var a domain.GitArtifact
	var created, updated, noChecks string
	if err := row.Scan(&a.ExecutionID, &a.Repository, &a.Branch, &a.TaskID, &a.StepID, &a.BaseSHA, &a.HeadSHA, &a.State,
		&a.PRNumber, &a.PRURL, &a.PRBase, &a.Error, &a.CI, &a.CIHeadSHA, &a.CIDetail, &noChecks, &a.CIWaivedHead,
		&a.CIWaivedByPolicy, &a.Merge, &a.MergeSHA, &a.MergeError, &a.MergeCause, &a.MergedHead,
		&created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return a, domain.ErrNotFound
		}
		return a, fmt.Errorf("reading the change set artifact: %w", err)
	}
	var err error
	if a.CreatedAt, err = parseTS(created); err != nil {
		return a, err
	}
	if noChecks != "" {
		if a.NoChecksSince, err = parseTS(noChecks); err != nil {
			return a, err
		}
	}
	a.UpdatedAt, err = parseTS(updated)
	return a, err
}

// optTS stores a zero time as ”.
func optTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// Artifact implements app.ChangeSets.
func (r *Repository) Artifact(ctx context.Context, executionID, repository, branch string) (domain.GitArtifact, error) {
	return scanArtifact(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE execution_id = ? AND repository = ? AND branch = ?`, executionID, repository, branch))
}

// TaskArtifacts implements app.ChangeSets.
func (r *Repository) TaskArtifacts(ctx context.Context, taskID string) ([]domain.GitArtifact, error) {
	return r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE task_id = ? ORDER BY created_at, repository, branch`, taskID)
}

// BranchArtifacts implements app.ChangeSets (KIN-37).
func (r *Repository) BranchArtifacts(ctx context.Context, repository, branch string) ([]domain.GitArtifact, error) {
	return r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE repository = ? AND branch = ? ORDER BY created_at`, repository, branch)
}

// MergedArtifacts implements app.ChangeSets (KIN-292).
func (r *Repository) MergedArtifacts(ctx context.Context, repository string, commits []string) ([]domain.GitArtifact, error) {
	b, err := json.Marshal(commits)
	if err != nil {
		return nil, err
	}
	return r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE repository = ? AND merge_state = 'merged' AND merge_sha <> '' AND merge_sha IN (SELECT value FROM json_each(?))
		ORDER BY updated_at, execution_id`, repository, string(b))
}

// VerifyingArtifacts implements app.ChangeSets (KIN-37): the open, unmerged artifacts of VERIFYING tasks and of
// tasks BLOCKED on CI.
func (r *Repository) VerifyingArtifacts(ctx context.Context, limit int) ([]domain.GitArtifact, error) {
	return r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE state = 'open' AND merge_state != 'merged' AND task_id IN (SELECT id FROM tasks
		WHERE state = 'VERIFYING' OR (state = 'BLOCKED' AND block_reason = 'ci'))
		ORDER BY updated_at, execution_id LIMIT ?`, limit)
}

// WorkingArtifacts implements app.ChangeSets (KIN-611).
func (r *Repository) WorkingArtifacts(ctx context.Context, limit int) ([]domain.GitArtifact, error) {
	return r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts
		WHERE state = 'open' AND merge_state != 'merged' AND task_id IN (SELECT id FROM tasks
		WHERE state = 'RUNNING' OR (state = 'BLOCKED' AND block_reason != 'ci'))
		ORDER BY updated_at, execution_id LIMIT ?`, limit)
}

func (r *Repository) artifacts(ctx context.Context, q string, args ...any) ([]domain.GitArtifact, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the change set: %w", err)
	}
	defer rows.Close()
	var out []domain.GitArtifact
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// TaskTitles maps task ids to their titles in one query per batch (the alert list's names, KIN-181); unknown ids are
// left out.
func (r *Repository) TaskTitles(ctx context.Context, ids []string) (map[string]string, error) {
	return db.Lookup(ctx, db.Conn(ctx, r.db), "tasks", "id", "title", ids)
}

// decisionJSON is an attempt's checked decision request as stored ("" none; KIN-480).
func decisionJSON(r *domain.DecisionRequest) (string, error) {
	if r == nil {
		return "", nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("encoding a decision request: %w", err)
	}
	return string(b), nil
}

// reviseStep writes a step of a revised execution: a new one is inserted, an old PENDING one takes the revision's
// title and dependencies (KIN-534).
func (r *Repository) reviseStep(ctx context.Context, c db.Executor, execID string, position int, s domain.Step) error {
	deps, err := json.Marshal(s.DependsOn)
	if err != nil {
		return fmt.Errorf("encoding dependencies: %w", err)
	}
	res, err := c.ExecContext(ctx, `UPDATE workflow_steps SET title = ?, repository = ?, depends_on = ? WHERE id = ? AND execution_id = ?
		AND state = 'PENDING'`, s.Title, s.Repository, string(deps), s.ID, execID)
	if err != nil {
		return fmt.Errorf("saving step %s: %w", s.Key, err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var known int
	if err := c.QueryRowContext(ctx, `SELECT count(*) FROM workflow_steps WHERE id = ?`, s.ID).Scan(&known); err != nil {
		return fmt.Errorf("saving step %s: %w", s.Key, err)
	}
	if known > 0 {
		return nil
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO workflow_steps(id, execution_id, position, step_key, title,
		repository, depends_on, state, wait_reason, reason, fence, runner_id, lease_expires_at, agent, model)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, execID, position, s.Key, s.Title, s.Repository, string(deps), s.State, nullStr(s.WaitReason), s.Reason,
		s.Fence, nullStr(s.RunnerID), nullTS(s.LeaseExpiresAt), s.Agent, s.Model); err != nil {
		return fmt.Errorf("adding step %s: %w", s.Key, err)
	}
	return nil
}

// SetTaskPaused implements app.Repository (KIN-533): it sets or clears the task's pause and reports whether that
// changed anything.
func (r *Repository) SetTaskPaused(ctx context.Context, taskID string, paused bool, by string, at time.Time) (bool, error) {
	var res sql.Result
	var err error
	if paused {
		res, err = db.Conn(ctx, r.db).ExecContext(ctx,
			`INSERT INTO task_pauses (task_id, paused_by, paused_at) VALUES (?, NULLIF(?, ''), ?) ON CONFLICT (task_id) DO NOTHING`,
			taskID, by, ts(at))
	} else {
		res, err = db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM task_pauses WHERE task_id = ?`, taskID)
	}
	if err != nil {
		return false, fmt.Errorf("setting the pause of task %s: %w", taskID, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TaskPaused implements app.Repository.
func (r *Repository) TaskPaused(ctx context.Context, taskID string) (bool, error) {
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM task_pauses WHERE task_id = ?`, taskID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("reading the pause of task %s: %w", taskID, err)
	}
	return n > 0, nil
}

// PausedTasks implements app.Repository.
func (r *Repository) PausedTasks(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	err := each(ctx, db.Conn(ctx, r.db), `SELECT task_id FROM task_pauses`, func(rows *sql.Rows) error {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		out[id] = true
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing paused tasks: %w", err)
	}
	return out, nil
}

// SetTaskPin implements app.Repository (KIN-538).
func (r *Repository) SetTaskPin(ctx context.Context, taskID string, pinned bool, at time.Time) (bool, error) {
	c := db.Conn(ctx, r.db)
	var res sql.Result
	var err error
	if pinned {
		res, err = c.ExecContext(ctx, `INSERT INTO task_queue_order (task_id, pinned_at) VALUES (?, ?)
			ON CONFLICT (task_id) DO UPDATE SET pinned_at = excluded.pinned_at WHERE pinned_at IS NULL`, taskID, ts(at))
	} else {
		res, err = c.ExecContext(ctx, `UPDATE task_queue_order SET pinned_at = NULL WHERE task_id = ? AND pinned_at IS NOT NULL`, taskID)
	}
	if err != nil {
		return false, fmt.Errorf("setting the pin of task %s: %w", taskID, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TaskPinned implements app.Repository.
func (r *Repository) TaskPinned(ctx context.Context, taskID string) (bool, error) {
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM task_queue_order WHERE task_id = ? AND pinned_at IS NOT NULL`, taskID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("reading the pin of task %s: %w", taskID, err)
	}
	return n > 0, nil
}

// SetTaskRaise implements app.Repository.
func (r *Repository) SetTaskRaise(ctx context.Context, taskID string, since time.Time) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO task_queue_order (task_id, raised_since) VALUES (?, ?)
		ON CONFLICT (task_id) DO UPDATE SET raised_since = excluded.raised_since`, taskID, ts(since))
	if err != nil {
		return fmt.Errorf("raising task %s: %w", taskID, err)
	}
	return nil
}
