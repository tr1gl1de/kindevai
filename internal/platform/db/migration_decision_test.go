package db

import (
	"strings"
	"testing"
)

// KIN-480: the rebuild of workflow_steps keeps every column of its rows, the attempts pointing at them (with their
// cascade), its indexes and the fence trigger; steps then take the wait reason decision, and decision requests are
// stored once per attempt with at most one open per step.
func TestDecisionMigrationKeepsStepsAndAttempts(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_decision_requests.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES ('t1', 'p1', 'T', 'RUNNING', 'x', 'x', 1)`,
		`INSERT INTO task_plan_revisions(task_id, revision, plan_json, plan_hash, risk, created_at)
			VALUES ('t1', 1, '{}', '`+strings.Repeat("a", 64)+`', 'L1', 'x')`,
		`INSERT INTO executions(id, task_id, plan_revision, plan_hash, state, max_parallel, created_at, version)
			VALUES ('e1', 't1', 1, 'h', 'RUNNING', 1, 'x', 1)`,
		`INSERT INTO workflow_steps(id, execution_id, position, step_key, title, repository, depends_on, state, wait_reason,
			reason, fence, runner_id, lease_expires_at, agent, model, wait_until, network_holds, review, review_round,
			pinned_runner, test_command, attempt_base, phase, ci_round, ci_feedback, conflict_round, resolving, resolve_from,
			conflicts, conflict_stop, conflict_allowed, conflict_beyond, resolved)
			VALUES ('s1', 'e1', 0, 'impl', 'Implement', 'api', '["x"]', 'WAITING', 'cli_limit', 'why', 7, 'r1', 'l', 'claude',
			'opus', 'w', 2, 1, 1, 'r1', 'make test', 3, 'review', 1, 'ci red', 2, 1, 4, '["a.go"]', 'stop', 1, 1, '{"x":1}')`,
		`INSERT INTO step_attempts(step_id, number, runner_id, fence, state, started_at, agent_session)
			VALUES ('s1', 1, 'r1', 7, 'CANCELLED', 'x', 'sess')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, `SELECT id, execution_id || position || step_key || title || repository || depends_on || state ||
		wait_reason || reason || fence || runner_id || lease_expires_at || agent || model || wait_until || network_holds ||
		review || review_round || pinned_runner || test_command || attempt_base || phase || ci_round || ci_feedback ||
		conflict_round || resolving || resolve_from || conflicts || conflict_stop || conflict_allowed || conflict_beyond ||
		resolved FROM workflow_steps`)
	if want := `e10implImplementapi["x"]WAITINGcli_limitwhy7r1lclaudeopusw211r1make test3review1ci red214["a.go"]stop11{"x":1}`; got["s1"] != want {
		t.Errorf("row = %q\nwant  %q", got["s1"], want)
	}
	if s := pairs(t, d, "SELECT step_id, agent_session || decision || decision_error FROM step_attempts")["s1"]; s != "sess" {
		t.Errorf("attempt = %q", s)
	}
	names := pairs(t, d, `SELECT name, 'x' FROM sqlite_master WHERE tbl_name = 'workflow_steps' AND type IN ('index', 'trigger')`)
	for _, n := range []string{"workflow_steps_lease", "workflow_steps_runner_state", "workflow_steps_pinned", "workflow_steps_fence_monotonic"} {
		if names[n] == "" {
			t.Errorf("%s lost", n)
		}
	}
	if fk := pairs(t, d, "SELECT 'n', count(*) FROM pragma_foreign_key_check")["n"]; fk != "0" {
		t.Errorf("foreign key violations: %s", fk)
	}
	execAll(t, d, "UPDATE workflow_steps SET wait_reason = 'decision' WHERE id = 's1'")
	if _, err := d.ExecContext(t.Context(), "UPDATE workflow_steps SET wait_reason = 'bogus' WHERE id = 's1'"); err == nil {
		t.Error("an unknown wait reason is accepted")
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE workflow_steps SET fence = 1 WHERE id = 's1'"); err == nil {
		t.Error("the fence went down")
	}
	insert := func(id string, fence int, state string) error {
		_, err := d.ExecContext(t.Context(), `INSERT INTO decision_requests(id, task_id, project_id, execution_id, step_id,
			step_key, fence, runner_id, agent, session, kind, question, options, recommended, state, answer, created_at, expires_at)
			VALUES (?, 't1', 'p1', 'e1', 's1', 'impl', ?, 'r1', 'claude', 'sess', 'choice', 'q', '[]', '', ?,
			CASE ? WHEN 'answered' THEN 'a' ELSE '' END, 'x', 'y')`, id, fence, state, state)
		return err
	}
	if err := insert("d1", 7, "open"); err != nil {
		t.Fatal(err)
	}
	if insert("d2", 8, "open") == nil {
		t.Error("two open requests for one step")
	}
	if insert("d3", 7, "answered") == nil {
		t.Error("two requests for one attempt")
	}
	if err := insert("d4", 9, "answered"); err != nil {
		t.Fatal(err)
	}
	execAll(t, d, "DELETE FROM tasks WHERE id = 't1'")
	if n := pairs(t, d, "SELECT 'n', (SELECT count(*) FROM step_attempts) + (SELECT count(*) FROM decision_requests)")["n"]; n != "0" {
		t.Errorf("rows left after the task's delete: %s", n)
	}
}
