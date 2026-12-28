package db

import "testing"

// KIN-699 AC1: artifacts and their share links survive the rebuild and get their task's project; a file may then
// belong to a project alone. Messages of the orchestrator chat get an empty origin.
func TestProjectFilesMigrationKeepsArtifactsAndShares(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_project_files.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x'), ('p2', 'beta', 'Beta', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES
			('t1', 'p1', 'T', 'READY', 'x', 'x', 1), ('t2', 'p2', 'T', 'READY', 'x', 'x', 1)`,
		`INSERT INTO plan_discussion_messages(id, task_id, role, author, plan_revision, text, status, sent_at, created_at, updated_at, version)
			VALUES ('m1', 't1', 'user', 'u1', 1, 'hello', 'FAILED', 'x', 'x', 'x', 3)`,
		`INSERT INTO agent_artifacts(id, task_id, step_id, fence, runner_id, message_id, name, size, sha256, kind, content_type, created_at) VALUES
			('f1', 't1', 's1', 2, 'r1', 'm1', 'o.txt', 7, 'ab', 'text', 'text/plain', 'c1'),
			('f2', 't2', 's2', 1, 'r2', NULL, 'p.md', 8, 'cd', 'markdown', 'text/markdown', 'c2')`,
		`INSERT INTO artifact_shares(id, artifact_id, task_id, token_hash, created_by, created_by_login, one_time, created_at, expires_at, used_at, uses)
			VALUES ('s1', 'f1', 't1', zeroblob(32), 'u1', 'max', 0, 'c', 'e', 'u', 4)`,
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('os', 'p1', 'x')",
		"INSERT INTO orchestrator_messages(id, session_id, project_id, role, text, created_at) VALUES ('om', 'os', 'p1', 'user', 'hi', 'x')",
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, `SELECT id, project_id || '|' || task_id || '|' || step_id || '|' || fence || '|' || runner_id || '|' ||
		COALESCE(message_id, '-') || '|' || name || '|' || size || '|' || sha256 || '|' || kind || '|' || content_type || '|' || created_at FROM agent_artifacts`)
	if len(got) != 2 || got["f1"] != "p1|t1|s1|2|r1|m1|o.txt|7|ab|text|text/plain|c1" ||
		got["f2"] != "p2|t2|s2|1|r2|-|p.md|8|cd|markdown|text/markdown|c2" {
		t.Fatalf("artifacts = %v", got)
	}
	share := pairs(t, d, `SELECT id, artifact_id || '|' || task_id || '|' || hex(token_hash) || '|' || created_by || '|' || created_by_login || '|' ||
		one_time || '|' || created_at || '|' || expires_at || '|' || used_at || '|' || uses FROM artifact_shares`)["s1"]
	if want := "f1|t1|0000000000000000000000000000000000000000000000000000000000000000|u1|max|0|c|e|u|4"; share != want {
		t.Fatalf("share = %q, want %q", share, want)
	}
	if o := pairs(t, d, "SELECT id, 'origin=' || origin FROM orchestrator_messages")["om"]; o != "origin=" {
		t.Errorf("origin = %q", o)
	}
	execAll(t, d, "UPDATE orchestrator_messages SET origin = 'mcp'")
	names := pairs(t, d, "SELECT name, 'x' FROM sqlite_master WHERE type = 'index' AND tbl_name IN ('agent_artifacts', 'artifact_shares')")
	for _, n := range []string{"agent_artifacts_task", "agent_artifacts_project", "agent_artifacts_created", "artifact_shares_artifact", "artifact_shares_expires"} {
		if names[n] == "" {
			t.Errorf("index %s missing", n)
		}
	}
	if fk := pairs(t, d, "SELECT 'n', count(*) FROM pragma_foreign_key_check")["n"]; fk != "0" {
		t.Errorf("foreign key violations: %s", fk)
	}

	const add = `INSERT INTO agent_artifacts(id, project_id, step_id, fence, runner_id, name, size, sha256, kind, content_type, created_at) VALUES `
	execAll(t, d, add+"('f3', 'p1', 'rep', 1, 'r1', 'logic.md', 1, 'ab', 'markdown', 'text/markdown', 'x')")
	for what, q := range map[string]string{
		"an artifact without a project": add + "('f4', NULL, 'rep', 1, 'r1', 'x.md', 1, 'ab', 'text', 'text/plain', 'x')",
		"an unknown project":            add + "('f4', 'nope', 'rep', 1, 'r1', 'x.md', 1, 'ab', 'text', 'text/plain', 'x')",
		"a name twice in an attempt":    add + "('f4', 'p1', 'rep', 1, 'r1', 'logic.md', 1, 'ab', 'text', 'text/plain', 'x')",
		"an unknown origin":             "UPDATE orchestrator_messages SET origin = 'bogus'",
	} {
		if _, err := d.ExecContext(t.Context(), q); err == nil {
			t.Errorf("%s is accepted", what)
		}
	}
	// The cascades still hold: a message detaches, a task takes its artifacts and links.
	execAll(t, d, "DELETE FROM plan_discussion_messages WHERE id = 'm1'")
	if n := pairs(t, d, "SELECT id, COALESCE(message_id, '-') FROM agent_artifacts")["f1"]; n != "-" {
		t.Errorf("deleted message still referenced: %q", n)
	}
	execAll(t, d, "DELETE FROM tasks WHERE id = 't1'")
	if left := pairs(t, d, "SELECT id, 'x' FROM agent_artifacts UNION ALL SELECT id, 'x' FROM artifact_shares"); len(left) != 2 || left["f2"] == "" || left["f3"] == "" {
		t.Errorf("after the task was deleted: %v", left)
	}
}
