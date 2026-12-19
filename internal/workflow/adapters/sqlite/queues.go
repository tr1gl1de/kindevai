package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var _ app.QueueRepository = (*Repository)(nil)

// The agent queues' inputs (KIN-243) in six queries whatever the number of tasks and steps: running executions,
// their steps, their attempts, the tasks, the plan revisions and the active planning runs. The running executions
// are found by executions_one_running / executions_state, held steps by workflow_steps_runner_state (migration 0064).

const runningExecs = `SELECT id FROM executions WHERE state = 'RUNNING'`

// heldTasks: waiting for the Owner's plan approval, or BLOCKED for an approval or CI.
const heldTasks = `state = 'AWAITING_APPROVAL' OR state = 'BLOCKED' AND block_reason IN ('approval', 'ci')`

const activePlanning = `state IN ('PREPARING', 'QUEUED', 'RUNNING')`

// QueueState implements app.QueueRepository. It takes no write lock (the read model must never hold the scheduler
// up); an execution whose task or revision changed between the reads is left out of this snapshot.
func (r *Repository) QueueState(ctx context.Context) (app.QueueState, error) {
	c := db.Conn(ctx, r.db)
	var out app.QueueState
	execs, err := r.runningExecutions(ctx, c)
	if err != nil {
		return out, err
	}
	tasks, err := r.queueTasks(ctx, c)
	if err != nil {
		return out, err
	}
	revs, err := r.queueRevisions(ctx, c)
	if err != nil {
		return out, err
	}
	for _, e := range execs {
		t, ok := tasks.taskIndex[e.TaskID]
		rev, okRev := revs[revKey{e.TaskID, e.PlanRevision}]
		if !ok || !okRev {
			continue
		}
		out.Executions = append(out.Executions, app.QueuedExecution{Execution: e, Task: t, Revision: rev,
			Priority: tasks.priority[t.ID]})
	}
	for _, t := range tasks.ordered {
		switch {
		case t.State == domain.TaskReady:
			if rev, ok := revs[revKey{t.ID, t.PlanRevision}]; ok {
				out.Ready = append(out.Ready, app.QueuedTask{Task: t, Revision: rev, Priority: tasks.priority[t.ID]})
			}
		case t.State == domain.TaskAwaitingApproval ||
			t.State == domain.TaskBlocked && (t.BlockReason == domain.WaitApproval || t.BlockReason == domain.WaitCI):
			out.Held = append(out.Held, app.QueuedTask{Task: t, Priority: tasks.priority[t.ID]})
		}
	}
	rows, err := c.QueryContext(ctx, `SELECT `+planningCols+` FROM planning_runs WHERE `+activePlanning+`
		ORDER BY created_at, rowid`)
	if err != nil {
		return out, fmt.Errorf("reading planning runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanPlanningRun(rows)
		if err != nil {
			return out, err
		}
		if t, ok := tasks.taskIndex[run.TaskID]; ok {
			out.Planning = append(out.Planning, app.QueuedPlanning{Run: run, Task: t, Priority: tasks.priority[t.ID]})
		}
	}
	return out, rows.Err()
}

// runningExecutions loads every running execution with its steps and attempts, oldest first (RunningExecutions).
func (r *Repository) runningExecutions(ctx context.Context, c db.Executor) ([]domain.Execution, error) {
	execs, err := runningExecutionRows(ctx, c)
	if err != nil {
		return nil, err
	}
	index := make(map[string]int, len(execs))
	for i, e := range execs {
		index[e.ID] = i
	}
	type at struct{ exec, step int }
	steps := map[string]at{}
	err = each(ctx, c, `SELECT execution_id, `+stepCols+` FROM workflow_steps
		WHERE execution_id IN (`+runningExecs+`) ORDER BY execution_id, position`, func(rows *sql.Rows) error {
		var execID string
		s, err := scanStep(rows, &execID)
		if err != nil {
			return err
		}
		if i, ok := index[execID]; ok {
			steps[s.ID] = at{i, len(execs[i].Steps)}
			execs[i].Steps = append(execs[i].Steps, s)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading steps: %w", err)
	}
	err = each(ctx, c, `SELECT a.step_id, `+attemptCols+` FROM step_attempts a
		JOIN workflow_steps s ON s.id = a.step_id WHERE s.execution_id IN (`+runningExecs+`) ORDER BY a.step_id, a.number`,
		func(rows *sql.Rows) error {
			var stepID string
			a, err := scanAttempt(rows, &stepID)
			if err != nil {
				return err
			}
			if p, ok := steps[stepID]; ok {
				s := &execs[p.exec].Steps[p.step]
				s.Attempts = append(s.Attempts, a)
			}
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("reading attempts: %w", err)
	}
	return execs, nil
}

func runningExecutionRows(ctx context.Context, c db.Executor) ([]domain.Execution, error) {
	var execs []domain.Execution
	err := each(ctx, c, `SELECT `+execCols+` FROM executions WHERE state = 'RUNNING' ORDER BY created_at, id`,
		func(rows *sql.Rows) error {
			var e domain.Execution
			var created string
			var finished sql.NullString
			if err := rows.Scan(&e.ID, &e.TaskID, &e.PlanRevision, &e.PlanHash, &e.State, &e.MaxParallel, &e.Reason,
				&created, &finished, &e.Version); err != nil {
				return err
			}
			var err error
			if e.CreatedAt, err = parseTS(created); err != nil {
				return fmt.Errorf("execution %s: %w", e.ID, err)
			}
			execs = append(execs, e)
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("reading running executions: %w", err)
	}
	return execs, nil
}

// each runs q and calls fn for every row.
func each(ctx context.Context, c db.Executor, q string, fn func(rows *sql.Rows) error, args ...any) error {
	rows, err := c.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type taskIndex = map[string]domain.Task

// queueTasks loads the tasks of running executions and active planning runs, the READY tasks and the held ones.
func (r *Repository) queueTasks(ctx context.Context, c db.Executor) (queueTasks, error) {
	order, err := queueOrders(ctx, c)
	if err != nil {
		return queueTasks{}, err
	}
	rows, err := c.QueryContext(ctx, `SELECT `+taskSelect+`, `+cardPriority+` FROM tasks t WHERE state = 'READY' OR `+heldTasks+`
		OR id IN (SELECT task_id FROM executions WHERE state = 'RUNNING')
		OR id IN (SELECT task_id FROM planning_runs WHERE `+activePlanning+`)
		ORDER BY created_at, id`)
	if err != nil {
		return queueTasks{}, fmt.Errorf("reading queued tasks: %w", err)
	}
	defer rows.Close()
	out := queueTasks{taskIndex: taskIndex{}, priority: map[string]trackerdomain.Priority{}}
	for rows.Next() {
		var p trackerdomain.Priority
		t, err := scanTask(withColumn{rows, &p})
		if err != nil {
			return queueTasks{}, err
		}
		if o, ok := order[t.ID]; ok {
			t.PinnedAt, t.RaisedSince, t.Pinned = o.pinned, o.raised, !o.pinned.IsZero()
		}
		out.taskIndex[t.ID], out.priority[t.ID] = t, p
		out.ordered = append(out.ordered, t)
	}
	return out, rows.Err()
}

// queueTasks is the tasks by id, and in order, with their cards' priorities.
type queueTasks struct {
	taskIndex
	ordered  []domain.Task
	priority map[string]trackerdomain.Priority
}

// withColumn scans one more column after the ones the reader asks for.
type withColumn struct {
	scanner
	extra any
}

func (w withColumn) Scan(dest ...any) error { return w.scanner.Scan(append(dest, w.extra)...) }

type revKey struct {
	task string
	n    int
}

// queueRevisions loads the plan revisions of running executions and READY tasks.
func (r *Repository) queueRevisions(ctx context.Context, c db.Executor) (map[revKey]domain.PlanRevision, error) {
	rows, err := c.QueryContext(ctx, `SELECT task_id, revision, plan_json, plan_hash, risk, created_by, created_at
		FROM task_plan_revisions WHERE (task_id, revision) IN (
			SELECT task_id, plan_revision FROM executions WHERE state = 'RUNNING'
			UNION SELECT id, plan_revision FROM tasks WHERE state = 'READY')`)
	if err != nil {
		return nil, fmt.Errorf("reading plan revisions: %w", err)
	}
	defer rows.Close()
	out := map[revKey]domain.PlanRevision{}
	for rows.Next() {
		var taskID, planJSON, hash, risk, by, created string
		var n int
		if err := rows.Scan(&taskID, &n, &planJSON, &hash, &risk, &by, &created); err != nil {
			return nil, fmt.Errorf("reading plan revision: %w", err)
		}
		at, err := parseTS(created)
		if err != nil {
			return nil, fmt.Errorf("reading plan revision: %w", err)
		}
		rev, err := domain.RestorePlanRevision(taskID, n, []byte(planJSON), hash, domain.Risk(risk), by, at)
		if err != nil {
			return nil, err
		}
		out[revKey{taskID, n}] = rev
	}
	return out, rows.Err()
}

// WorkSamples implements app.QueueRepository: the agent time of the last perKey succeeded attempts with a complete
// work period that ended at or after since, per phase (attempt role) and CLI, newest first. The partial index
// step_attempts_samples (migration 0066) bounds the read to the recent succeeded attempts.
func (r *Repository) WorkSamples(ctx context.Context, perKey int, since time.Time) (map[app.QueueKey][]time.Duration, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT role, agent, work_started_at, work_ended_at FROM (
		SELECT role, agent, work_started_at, work_ended_at,
			row_number() OVER (PARTITION BY CASE WHEN role = 'implementer' THEN '' ELSE role END, agent
				ORDER BY finished_at DESC) AS n
		FROM step_attempts
		WHERE state = 'SUCCEEDED' AND work_incomplete = 0 AND finished_at >= ? AND agent != ''
			AND work_started_at IS NOT NULL AND work_ended_at IS NOT NULL)
		WHERE n <= ? ORDER BY n`, ts(since), perKey)
	if err != nil {
		return nil, fmt.Errorf("reading work samples: %w", err)
	}
	defer rows.Close()
	out := map[app.QueueKey][]time.Duration{}
	for rows.Next() {
		var role, agent, start, end string
		if err := rows.Scan(&role, &agent, &start, &end); err != nil {
			return nil, fmt.Errorf("reading work samples: %w", err)
		}
		s, err1 := parseTS(start)
		e, err2 := parseTS(end)
		if err1 != nil || err2 != nil {
			continue
		}
		a := domain.Attempt{State: domain.AttemptSucceeded, WorkStart: &s, WorkEnd: &e}
		if d, ok := a.SucceededWork(); ok {
			k := app.QueueKey{Phase: domain.AttemptQueuePhase(role), Agent: agent}
			out[k] = append(out[k], d)
		}
	}
	return out, rows.Err()
}

type queueOrder struct{ pinned, raised time.Time }

// queueOrders reads the pins and raises (KIN-538) of every task that has one.
func queueOrders(ctx context.Context, c db.Executor) (map[string]queueOrder, error) {
	out := map[string]queueOrder{}
	err := each(ctx, c, `SELECT task_id, pinned_at, raised_since FROM task_queue_order`, func(rows *sql.Rows) error {
		var id string
		var pinned, raised sql.NullString
		if err := rows.Scan(&id, &pinned, &raised); err != nil {
			return err
		}
		var o queueOrder
		var err error
		if pinned.Valid {
			if o.pinned, err = parseTS(pinned.String); err != nil {
				return err
			}
		}
		if raised.Valid {
			if o.raised, err = parseTS(raised.String); err != nil {
				return err
			}
		}
		out[id] = o
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the queue order: %w", err)
	}
	return out, nil
}
