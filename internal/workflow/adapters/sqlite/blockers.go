package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var _ app.BlockerRepository = (*Repository)(nil)

// BlockerState implements app.BlockerRepository (KIN-244) in at most six queries whatever the number of tasks: the tasks,
// the waiting steps, the failed steps, the active planner runs, the open questions and the unmerged pull requests. No write lock is
// taken; a record that changed between the reads is at worst one poll old.
func (r *Repository) BlockerState(ctx context.Context, projectIDs []string, failedSince time.Time) (app.BlockerState, error) {
	var out app.BlockerState
	if len(projectIDs) == 0 {
		return out, nil
	}
	c := db.Conn(ctx, r.db)
	inProjects := "t.project_id IN (?" + strings.Repeat(", ?", len(projectIDs)-1) + ")"
	ids := make([]any, len(projectIDs), len(projectIDs)+1)
	for i, id := range projectIDs {
		ids[i] = id
	}
	// A failure without a card ages out (domain.FailedBlockerAge); a card's lasts until the card is done.
	failed := `t.state = 'FAILED' AND (t.local_issue_id IS NULL AND t.updated_at >= ? OR t.local_issue_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM tracker_issues i JOIN tracker_columns tc ON tc.id = i.column_id
			WHERE i.id = t.local_issue_id AND tc.category = 'done'))`
	withSince := append(ids[:len(ids):len(ids)], ts(failedSince))

	err := each(ctx, c, `SELECT `+taskSelect+` FROM tasks t WHERE `+inProjects+`
		AND (t.state IN ('ANALYZING', 'AWAITING_APPROVAL', 'RUNNING', 'VERIFYING', 'BLOCKED') OR `+failed+`)
		ORDER BY t.created_at, t.id`, func(rows *sql.Rows) error {
		t, err := scanTask(rows)
		out.Tasks = append(out.Tasks, t)
		return err
	}, withSince...)
	if err != nil {
		return out, fmt.Errorf("reading held tasks: %w", err)
	}

	steps := map[string]int{}
	var stepIDs []string
	step := func(rows *sql.Rows) error {
		var b app.BlockedStep
		var started string
		var err error
		if b.Step, err = scanStep(rows, &b.TaskID, &started); err != nil {
			return err
		}
		if b.Started, err = parseTS(started); err != nil {
			return err
		}
		steps[b.Step.ID] = len(out.Steps)
		stepIDs = append(stepIDs, b.Step.ID)
		out.Steps = append(out.Steps, b)
		return nil
	}
	cols := "s." + strings.Join(strings.Fields(stepCols), " s.")
	err = each(ctx, c, `SELECT e.task_id, e.created_at, `+cols+` FROM executions e
		JOIN tasks t ON t.id = e.task_id JOIN workflow_steps s ON s.execution_id = e.id
		WHERE e.state = 'RUNNING' AND s.state = 'WAITING' AND `+inProjects+`
		ORDER BY e.created_at, e.id, s.position`, step, ids...)
	if err != nil {
		return out, fmt.Errorf("reading waiting steps: %w", err)
	}
	err = each(ctx, c, `SELECT e.task_id, e.created_at, `+cols+` FROM tasks t
		JOIN executions e ON e.task_id = t.id AND e.plan_revision = t.plan_revision
		JOIN workflow_steps s ON s.execution_id = e.id
		WHERE `+inProjects+` AND `+failed+` AND e.state = 'FAILED' AND s.state = 'FAILED'
		ORDER BY e.created_at, e.id, s.position`, step, withSince...)
	if err != nil {
		return out, fmt.Errorf("reading failed steps: %w", err)
	}
	if err := r.lastAttempts(ctx, c, stepIDs, func(stepID string, a domain.Attempt) {
		s := &out.Steps[steps[stepID]].Step
		s.Attempts = []domain.Attempt{a}
	}); err != nil {
		return out, err
	}

	// Not scanPlanningRun: every poll of an unchanged board comes here, and decoding the contexts (each card's whole
	// text) was two fifths of its time (KIN-253).
	err = each(ctx, c, `SELECT id, task_id, kind, state, agent, wait_reason, wait_detail, not_before, created_at
		FROM planning_runs WHERE `+activePlanning+` AND kind = 'plan'
		AND task_id IN (SELECT t.id FROM tasks t WHERE `+inProjects+`)`, func(rows *sql.Rows) error {
		var run domain.PlanningRun
		var notBefore sql.NullString
		var created string
		err := rows.Scan(&run.ID, &run.TaskID, &run.Kind, &run.State, &run.Agent, &run.WaitReason, &run.WaitDetail,
			&notBefore, &created)
		if err == nil {
			run.NotBefore, err = parseNullTS(notBefore)
		}
		if err == nil {
			run.CreatedAt, err = parseTS(created)
		}
		out.Planning = append(out.Planning, run)
		return err
	}, ids...)
	if err != nil {
		return out, fmt.Errorf("reading planning runs: %w", err)
	}

	// Asked only when a step waits for an answer: the common unchanged board stays within its query budget.
	if slices.ContainsFunc(out.Steps, func(b app.BlockedStep) bool { return b.Step.WaitReason == domain.WaitDecision }) {
		out.Questions = map[string]string{}
		err = each(ctx, c, `SELECT step_id, question FROM decision_requests t WHERE state = 'open' AND `+inProjects,
			func(rows *sql.Rows) error {
				var step, question string
				err := rows.Scan(&step, &question)
				out.Questions[step] = question
				return err
			}, ids...)
		if err != nil {
			return out, fmt.Errorf("reading open questions: %w", err)
		}
	}

	out.Artifacts, err = r.artifacts(ctx, `SELECT `+artifactCols+` FROM change_set_artifacts WHERE merge_state != 'merged'
		AND execution_id IN (SELECT e.id FROM tasks t
			JOIN executions e ON e.task_id = t.id AND e.plan_revision = t.plan_revision
			WHERE `+inProjects+` AND (t.state = 'VERIFYING' OR t.state = 'BLOCKED' AND t.block_reason = 'ci'))
		ORDER BY created_at, repository, branch`, ids...)
	return out, err
}

// lastAttempts calls fn with the last attempt of each step that has one.
func (r *Repository) lastAttempts(ctx context.Context, c db.Executor, stepIDs []string, fn func(stepID string, a domain.Attempt)) error {
	const batch = 500
	for len(stepIDs) > 0 {
		part := stepIDs[:min(batch, len(stepIDs))]
		stepIDs = stepIDs[len(part):]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		err := each(ctx, c, `SELECT a.step_id, `+attemptCols+` FROM step_attempts a WHERE a.step_id IN (?`+
			strings.Repeat(", ?", len(part)-1)+`)
			AND a.number = (SELECT max(n.number) FROM step_attempts n WHERE n.step_id = a.step_id)`,
			func(rows *sql.Rows) error {
				var id string
				a, err := scanAttempt(rows, &id)
				if err == nil {
					fn(id, a)
				}
				return err
			}, args...)
		if err != nil {
			return fmt.Errorf("reading last attempts: %w", err)
		}
	}
	return nil
}
