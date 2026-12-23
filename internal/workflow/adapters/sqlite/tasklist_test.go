package sqlite_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-627: with a few thousand tasks every read of the task list reaches them through an index, and a page follows
// the list's order.
func TestTaskListReads(t *testing.T) {
	t.Parallel()
	d, counter := dbtest.OpenCounted(t)
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')"); err != nil {
		t.Fatal(err)
	}
	// 4000 tasks of p1, three in four over, two at each instant.
	if _, err := d.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 3999)
		INSERT INTO tasks(id, project_id, title, state, block_reason, blocked_from, created_at, updated_at, version)
		SELECT printf('t%04d', i), 'p1', 'x', CASE i % 8 WHEN 0 THEN 'BLOCKED' WHEN 1 THEN 'READY' ELSE 'COMPLETED' END,
			CASE WHEN i % 8 = 0 THEN 'ci' END, CASE WHEN i % 8 = 0 THEN 'RUNNING' END,
			printf('2026-12-%02dT%02d:%02d:00.000000000Z', 1 + i / 2880, i / 120 % 24, i / 2 % 60), '2026-12-01T00:00:00.000000000Z', 1
		FROM n`); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.New(d)
	open := []domain.TaskState{domain.TaskBlocked, domain.TaskReady}
	got, err := repo.TaskStandings(ctx, []string{"p1"}, open)
	if err != nil || len(got) != 1000 {
		t.Fatalf("standings %d %v", len(got), err)
	}
	counts, err := repo.TaskCounts(ctx, []string{"p1"}, []domain.TaskState{domain.TaskCompleted, domain.TaskFailed})
	if err != nil || len(counts) != 1 || counts[domain.TaskCompleted] != 3000 {
		t.Fatalf("counts %v %v", counts, err)
	}
	if none, err := repo.TaskStandings(ctx, nil, open); err != nil || len(none) != 0 {
		t.Fatalf("no projects: %v %v", none, err)
	}
	// Pages meet without a gap, also between tasks of the same instant.
	f := app.TaskFilter{ProjectIDs: []string{"p1"}}
	first, err := repo.ListTasks(ctx, f, 3)
	if err != nil {
		t.Fatal(err)
	}
	f.Before = &app.TaskCursor{CreatedAt: first[2].CreatedAt, ID: first[2].ID}
	next, err := repo.ListTasks(ctx, f, 2)
	if err != nil || first[2].ID != "t3997" || next[0].ID != "t3996" {
		t.Fatalf("pages %v %v %v", first, next, err)
	}

	// The plans of the statements the repository really issues: a part of them runs, so AgentTimes reads attempts too.
	if _, err := d.ExecContext(ctx, `INSERT INTO task_agent_time(task_id, settled_ns, settled_status, running)
		SELECT id, 1, 'complete', CASE WHEN id = 't3992' THEN 1 ELSE 0 END FROM tasks`); err != nil {
		t.Fatal(err)
	}
	ids := []string{"t3992", "t3993"}
	projects := app.TaskFilter{ProjectIDs: []string{"p1"}}
	for name, read := range map[string]func() error{
		"standings": func() error { _, err := repo.TaskStandings(ctx, []string{"p1"}, open); return err },
		"counts":    func() error { _, err := repo.TaskCounts(ctx, []string{"p1"}, open); return err },
		"page":      func() error { _, err := repo.ListTasks(ctx, f, 201); return err },
		"page by ids": func() error {
			_, err := repo.ListTasks(ctx, app.TaskFilter{ProjectIDs: []string{"p1"}, TaskIDs: ids}, 201)
			return err
		},
		"agent times of a filter": func() error { _, _, err := repo.AgentTimes(ctx, projects, ids, t0); return err },
		"agent times of ids": func() error {
			_, _, err := repo.AgentTimes(ctx, app.TaskFilter{ProjectIDs: []string{"p1"}, TaskIDs: ids}, ids, t0)
			return err
		},
		"spans": func() error { _, err := repo.ExecutionSpans(ctx, ids); return err },
	} {
		var err error
		statements := counter.Record(func() { err = read() })
		if err != nil || len(statements) == 0 {
			t.Fatalf("%s: %d statements, %v", name, len(statements), err)
		}
		for _, s := range statements {
			plan := explain(t, d, s)
			// A scan of json_each is the list of ids itself; any other SCAN reads a whole table or index.
			for line := range strings.Lines(plan) {
				if strings.HasPrefix(line, "SCAN ") && !strings.Contains(line, "json_each") {
					t.Errorf("%s reads everything: %s\n%s", name, s.SQL, plan)
				}
			}
		}
	}
}

func explain(t *testing.T, d *sql.DB, s dbtest.Statement) string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+s.SQL, s.Args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Log(s.SQL, "\n", plan.String())
	return plan.String()
}
