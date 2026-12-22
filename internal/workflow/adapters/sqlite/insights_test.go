package sqlite_test

import (
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

const insightsTS = "2006-01-02T15:04:05.000000000Z07:00"

func TestOverviewReads(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	at := func(day, hour int) string {
		return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC).Format(insightsTS)
	}
	// Only the reads are under test: rows are inserted directly, without their plans and executions.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA foreign_keys = OFF")
	exec("INSERT INTO projects(id, slug, name, created_at) VALUES ('p2', 'beta', 'Beta', 'x')")
	task := func(id, project, state, created, updated string) {
		reason, from := any(nil), any(nil)
		if state == "BLOCKED" {
			reason, from = "ci", "RUNNING"
		}
		exec(`INSERT INTO tasks(id, project_id, title, state, block_reason, blocked_from, created_at, updated_at, version)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)`, id, project, "Task "+id, state, reason, from, created, updated)
	}
	task("t1", "p1", "COMPLETED", at(1, 8), at(5, 10))
	task("t2", "p1", "COMPLETED", at(1, 8), at(1, 9)) // before since
	task("t3", "p1", "FAILED", at(2, 8), at(6, 10))
	task("t4", "p1", "RUNNING", at(3, 8), at(6, 11))
	task("t5", "p2", "COMPLETED", at(3, 8), at(6, 12)) // another project
	task("t6", "p1", "BLOCKED", at(3, 8), at(6, 9))
	merge := func(task, state, updated string, n int) {
		exec(`INSERT INTO change_set_artifacts(execution_id, repository, branch, task_id, step_id, head_sha, state,
			pr_number, pr_url, created_at, updated_at, merge_state) VALUES (?, 'acme/web', 'feature/x', ?, 's', 'h', 'open',
			?, 'https://gh/pr', ?, ?, ?)`, "e-"+task, task, n, updated, updated, state)
	}
	merge("t1", "merged", at(5, 9), 11)
	merge("t4", "waiting", at(6, 9), 12)
	merge("t5", "merged", at(6, 9), 13)
	exec(`INSERT INTO task_agent_time(task_id, settled_ns, settled_status, running) VALUES
		('t1', ?, 'complete', 0), ('t2', ?, 'complete', 0), ('t4', 0, 'none', 1), ('t5', ?, 'complete', 0)`,
		int64(time.Hour), int64(2*time.Hour), int64(4*time.Hour))
	exec("PRAGMA foreign_keys = ON")

	repo := sqlite.New(d)
	since := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	got, err := repo.Delivery(ctx, []string{"p1"}, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Completed) != 1 || got.Completed[0].Format(insightsTS) != at(5, 10) {
		t.Errorf("completed %v, want t1 only", got.Completed)
	}
	if len(got.Merges) != 1 || got.Merges[0].TaskID != "t1" || got.Merges[0].Number != 11 ||
		got.Merges[0].MergedAt.Format(insightsTS) != at(5, 9) || got.Merges[0].TaskCreatedAt.Format(insightsTS) != at(1, 8) {
		t.Errorf("merges %+v, want t1's", got.Merges)
	}
	if len(got.Work) != 1 || got.Work[0].Duration != time.Hour {
		t.Errorf("work %+v, want t1's hour", got.Work)
	}

	states, err := repo.TasksByState(ctx, []string{"p1"})
	if err != nil {
		t.Fatal(err)
	}
	if states["COMPLETED"] != 2 || states["FAILED"] != 1 || states["RUNNING"] != 1 || states["BLOCKED"] != 1 || len(states) != 4 {
		t.Errorf("states %v", states)
	}

	failed, err := repo.FailedSince(ctx, []string{"p1", "p2"}, since, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].TaskID != "t3" || failed[0].TaskTitle != "Task t3" {
		t.Errorf("failed %+v", failed)
	}

	// KIN-584: what finished since a visit, of the asked projects only, newest first, at most the limit.
	done, err := repo.EndedSince(ctx, []string{"p1"}, "COMPLETED", since, 10)
	if err != nil || len(done) != 1 || done[0].TaskID != "t1" || done[0].At.Format(insightsTS) != at(5, 10) {
		t.Errorf("completed since: %+v %v", done, err)
	}
	all, err := repo.EndedSince(ctx, []string{"p1", "p2"}, "COMPLETED", time.Time{}, 10)
	if err != nil || len(all) < 2 || all[0].At.Before(all[1].At) {
		t.Errorf("newest first: %+v %v", all, err)
	}
	if one, err := repo.EndedSince(ctx, []string{"p1", "p2"}, "COMPLETED", time.Time{}, 1); err != nil || len(one) != 1 {
		t.Errorf("limit: %+v %v", one, err)
	}
	if none, err := repo.EndedSince(ctx, nil, "COMPLETED", time.Time{}, 10); err != nil || len(none) != 0 {
		t.Errorf("no projects: %+v %v", none, err)
	}

	both, err := repo.Delivery(ctx, []string{"p1", "p2"}, since)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range both.Merges {
		ids = append(ids, m.TaskID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"t1", "t5"}) {
		t.Errorf("merges of both projects %v", ids)
	}
	if none, err := repo.Delivery(ctx, nil, since); err != nil || len(none.Completed)+len(none.Merges)+len(none.Work) != 0 {
		t.Errorf("no projects: %+v, %v", none, err)
	}
}
