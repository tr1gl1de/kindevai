package sqlite_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type queuePool struct{ cands []app.Candidate }

func (p queuePool) Candidates(context.Context, string) ([]app.Candidate, error) {
	return slices.Clone(p.cands), nil
}

type queueDispatcher struct{}

func (queueDispatcher) Assign(context.Context, string, app.Assignment) error        { return nil }
func (queueDispatcher) Cancel(context.Context, string, string, int64, string) error { return nil }

type allVisible struct{}

func (allVisible) Visible(context.Context, auth.Principal) (map[string]string, error) {
	return map[string]string{"p1": app.RoleOwner}, nil
}

type queueDirectory []app.QueueRunner

func (d queueDirectory) QueueRunners(context.Context) ([]app.QueueRunner, error) { return d, nil }

var planSeq atomic.Int64

// wideplan has its own directory, so the tasks made from it do not overlap (KIN-536).
func wideplan(n int) domain.Plan {
	p := domain.Plan{Risk: domain.RiskL1, MaxParallel: n, Summary: "s"}
	dir := fmt.Sprintf("d%d/", planSeq.Add(1))
	for i := range n {
		p.Steps = append(p.Steps, domain.PlanStep{Key: fmt.Sprintf("s%d", i), Title: "Step", Repository: "api",
			Scope: []string{dir}})
	}
	return p
}

// queueEnv makes tasks running executions of steps steps each, plus one READY task; the runner r1 has slots
// slots, so Schedule claims some of the steps.
func queueEnv(t testing.TB, d *sql.DB, tasks, steps, slots int) (*app.Queues, *app.Service) {
	t.Helper()
	ctx := context.Background()
	clock := t0
	svc := service(d, func() time.Time { return clock })
	svc.Runners = queuePool{cands: []app.Candidate{{ID: "r1", DiskHeavyAllowed: true, MaxParallel: slots}}}
	svc.Dispatcher, svc.Access = queueDispatcher{}, allVisible{}
	for i := range tasks + 1 {
		clock = clock.Add(time.Second)
		task, err := svc.CreateTask(ctx, "p1", fmt.Sprintf("Task %d", i), "", "u1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SubmitPlan(ctx, task.ID, wideplan(steps), "planner"); err != nil {
			t.Fatal(err)
		}
		if i == tasks {
			break // stays READY
		}
		if _, err := svc.StartExecution(ctx, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Claim up to slots steps without starting the READY task: schedule each running execution.
	ids, err := sqlite.New(d).RunningExecutions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		e, _ := sqlite.New(d).Execution(ctx, id)
		if err := svc.ScheduleTask(ctx, e.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	q := &app.Queues{Service: svc, Repo: sqlite.New(d), Runners: queueDirectory{
		{ID: "r1", Name: "box", Availability: app.RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: slots}}}
	return q, svc
}

// dump hashes every row of every table: the database's whole state.
func dump(t *testing.T, d *sql.DB) [32]byte {
	t.Helper()
	var tables []string
	query(t, d, `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`, func(rows *sql.Rows) {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	})
	h := sha256.New()
	for _, tbl := range tables {
		query(t, d, `SELECT * FROM "`+tbl+`"`, func(rows *sql.Rows) {
			cols, _ := rows.Columns()
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(h, "%s %v\n", tbl, vals)
		})
	}
	return [32]byte(h.Sum(nil))
}

func query(t *testing.T, d *sql.DB, q string, fn func(rows *sql.Rows)) {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		fn(rows)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// The projection does not change the database (acceptance criterion): every table is the same before and after.
func TestQueueSnapshotLeavesTheDatabaseUnchanged(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	q, _ := queueEnv(t, d, 3, 2, 2)
	before := dump(t, d)
	snap, err := q.Snapshot(t.Context(), auth.Principal{UserID: "u1", Owner: true})
	if err != nil {
		t.Fatal(err)
	}
	if after := dump(t, d); after != before {
		t.Fatal("the snapshot changed the database")
	}
	// 2 claimed, 4 waiting for the busy runner, then the READY task: one item that waits for a slot (KIN-536).
	if len(snap.Running) != 2 || len(snap.Queue) != 5 || snap.Queue[0].Wait != app.WaitRunnersBusy ||
		snap.Queue[4].Kind != app.QueueItemTask || snap.Queue[4].Wait != app.WaitTaskSlots {
		t.Fatalf("running %d, queue %+v", len(snap.Running), snap.Queue)
	}
}

// QueueState reads what the scheduler reads, in its order: running executions with steps and attempts (as
// Execution loads them), READY tasks, held tasks and active planning runs.
func TestQueueStateMatchesTheSchedulersReads(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	queueEnv(t, d, 3, 2, 2)
	repo := sqlite.New(d)
	ctx := t.Context()
	st, err := repo.QueueState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := repo.RunningExecutions(ctx)
	if len(st.Executions) != len(ids) {
		t.Fatalf("executions %d, want %d", len(st.Executions), len(ids))
	}
	for i, id := range ids {
		want, _ := repo.Execution(ctx, id)
		got := st.Executions[i]
		if got.Execution.ID != id || !slices.EqualFunc(got.Execution.Steps, want.Steps, func(a, b domain.Step) bool {
			return a.ID == b.ID && a.State == b.State && a.RunnerID == b.RunnerID && len(a.Attempts) == len(b.Attempts)
		}) || got.Task.ID != want.TaskID || got.Revision.Number() != want.PlanRevision {
			t.Fatalf("execution %d = %+v, want %+v", i, got.Execution, want)
		}
	}
	ready, _ := repo.TasksInState(ctx, domain.TaskReady)
	if len(st.Ready) != 1 || st.Ready[0].Task.ID != ready[0] || len(st.Ready[0].Revision.Plan().Steps) != 2 {
		t.Fatalf("ready %+v, want %v", st.Ready, ready)
	}
	if len(st.Held) != 0 || len(st.Planning) != 0 {
		t.Fatalf("held %v planning %v", st.Held, st.Planning)
	}
}

// ETA samples: the last perKey succeeded attempts with a complete work period, per phase and CLI.
func TestWorkSamples(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	queueEnv(t, d, 1, 1, 1)
	ctx := t.Context()
	var stepID string
	if err := d.QueryRowContext(ctx, `SELECT id FROM workflow_steps LIMIT 1`).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	insert := func(n int, state, role, agent string, minutes int, incomplete int) {
		start := t0.Add(time.Duration(n) * time.Hour)
		end := start.Add(time.Duration(minutes) * time.Minute)
		f := func(x time.Time) string { return x.UTC().Format("2006-01-02T15:04:05.000000000Z07:00") }
		if _, err := d.ExecContext(ctx, `INSERT INTO step_attempts(step_id, number, runner_id, fence, state, started_at,
			finished_at, agent, role, work_started_at, work_ended_at, work_incomplete) VALUES (?, ?, 'r1', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			stepID, 100+n, 100+n, state, f(start), f(end), agent, role, f(start), f(end), incomplete); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		insert(i, "SUCCEEDED", "", "codex", i+1, 0) // 1..4 min, old
	}
	insert(4, "SUCCEEDED", "implementer", "codex", 10, 0) // newest
	insert(5, "FAILED", "", "codex", 99, 0)
	insert(6, "SUCCEEDED", "", "codex", 99, 1)
	insert(7, "SUCCEEDED", "reviewer", "claude", 3, 0)
	insert(-1, "SUCCEEDED", "reviewer", "claude", 50, 0) // ended before since
	s, err := sqlite.New(d).WorkSamples(ctx, 3, t0)
	if err != nil {
		t.Fatal(err)
	}
	impl := s[app.QueueKey{Phase: domain.QueuePhaseImplement, Agent: "codex"}]
	if !slices.Equal(impl, []time.Duration{10 * time.Minute, 4 * time.Minute, 3 * time.Minute}) {
		t.Fatalf("implement samples %v (all %v)", impl, s)
	}
	if rv := s[app.QueueKey{Phase: domain.QueuePhaseReview, Agent: "claude"}]; !slices.Equal(rv, []time.Duration{3 * time.Minute}) {
		t.Fatalf("review samples %v", rv)
	}
}

// 200 active steps are projected within the budget (RFC KB KIN-A-34 §10: < 50 ms on the 1 vCPU box), as processor
// time: a loaded CI machine does not stretch it. The race detector slows the pure-Go SQLite driver some thirty times:
// `make test-budget` (a CI step) runs this without it.
func TestQueueSnapshotBudget(t *testing.T) { // not parallel: dbtest.CPUTime measures the whole process
	if raceEnabled {
		t.Skip("a time budget: make test-budget")
	}
	d, _ := testDB(t)
	q, _ := queueEnv(t, d, 40, 5, 20)
	const budget = 50 * time.Millisecond
	owner := auth.Principal{UserID: "u1", Owner: true}
	took := dbtest.CPUTime(t, 9, func() {
		snap, err := q.Snapshot(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Running)+len(snap.Queue) != 201 { // the READY task waits as one item for a slot (KIN-536)
			t.Fatalf("items %d + %d", len(snap.Running), len(snap.Queue))
		}
	})
	if took > budget {
		t.Fatalf("snapshot of 200 active steps took %v of processor time, budget %v", took, budget)
	}
	t.Logf("snapshot of 200 active steps: %v", took)
}

// BenchmarkQueueSnapshot: go test -bench QueueSnapshot ./internal/workflow/adapters/sqlite/
func BenchmarkQueueSnapshot(b *testing.B) {
	d := dbtest.Open(b)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
	} {
		if _, err := d.ExecContext(b.Context(), q); err != nil {
			b.Fatal(err)
		}
	}
	q, _ := queueEnv(b, d, 40, 5, 20)
	owner := auth.Principal{UserID: "u1", Owner: true}
	for b.Loop() {
		if _, err := q.Snapshot(b.Context(), owner); err != nil {
			b.Fatal(err)
		}
	}
}

// raceEnabled is set by race_test.go when the race detector is on.
var raceEnabled bool

// The ETA samples read uses the partial index of recent succeeded attempts, never a scan of the attempt history.
func TestWorkSamplesUseTheirIndex(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	var plan []string
	query(t, d, `EXPLAIN QUERY PLAN SELECT role, agent, work_started_at, work_ended_at FROM step_attempts
		WHERE state = 'SUCCEEDED' AND work_incomplete = 0 AND finished_at >= '2026' AND agent != ''
			AND work_started_at IS NOT NULL AND work_ended_at IS NOT NULL`, func(rows *sql.Rows) {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	})
	if !slices.ContainsFunc(plan, func(s string) bool { return strings.Contains(s, "step_attempts_samples") }) {
		t.Fatalf("query plan %v", plan)
	}
}

func (allVisible) Starter(context.Context, string, string) (app.Starter, error) {
	return app.Starter{Manager: true, MayStart: true, MayBePlanned: true}, nil
}
