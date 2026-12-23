package sqlite_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-627: with a few thousand tasks every read of the task list reaches them through an index, and a page follows
// the list's order.
func TestTaskListReads(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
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
	for name, q := range map[string]string{
		"standings": "SELECT t.id, t.state, t.block_reason, t.created_at FROM tasks t WHERE t.project_id IN ('p1') AND t.state IN ('BLOCKED', 'READY')",
		"counts":    "SELECT t.state, count(*) FROM tasks t WHERE t.project_id IN ('p1') AND t.state IN ('COMPLETED') GROUP BY t.state",
		"page":      "SELECT * FROM tasks t WHERE t.project_id IN ('p1') AND (t.created_at, t.id) < ('x', 'y') ORDER BY created_at DESC, id DESC LIMIT 201",
		"page by ids": `SELECT * FROM tasks t WHERE t.project_id IN ('p1') AND t.id IN (SELECT value FROM json_each('["a"]'))
			ORDER BY created_at DESC, id DESC LIMIT 201`,
	} {
		plan := explain(t, d, q)
		if !strings.Contains(plan, "SEARCH t USING") {
			t.Errorf("%s does not use an index:\n%s", name, plan)
		}
	}
}

func explain(t *testing.T, d *sql.DB, q string) string {
	t.Helper()
	var plan strings.Builder
	query(t, d, "EXPLAIN QUERY PLAN "+q, func(rows *sql.Rows) {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	})
	t.Log(q, "\n", plan.String())
	return plan.String()
}
