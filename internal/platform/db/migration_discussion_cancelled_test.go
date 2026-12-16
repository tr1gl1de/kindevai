package db

import "testing"

// KIN-459: the rebuild of plan_discussion_messages keeps rows, attachments pointing at them and every index, and
// the table takes the CANCELLED status afterwards.
func TestDiscussionCancelledMigrationKeepsRowsAndIndexes(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_discussion_message_cancelled.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES ('t1', 'p1', 'T', 'READY', 'x', 'x', 1)`,
		`INSERT INTO plan_discussion_messages(id, task_id, role, author, plan_revision, text, status, sent_at, created_at, updated_at, version, details_json, request_key)
			VALUES ('m1', 't1', 'user', 'u1', 1, 'hello', 'FAILED', 'x', 'x', 'x', 3, '{"a":"b"}', 'k1')`,
		`INSERT INTO plan_discussion_attachments(id, task_id, message_id, uploaded_by, name, size, content_type, kind, sha256, created_at)
			VALUES ('a1', 't1', 'm1', 'u1', 'a.txt', 1, 'text/plain', 'text', 'ab', 'x')`,
		`INSERT INTO agent_artifacts(id, task_id, step_id, fence, runner_id, message_id, name, size, sha256, kind, content_type, created_at)
			VALUES ('f1', 't1', 's1', 1, 'r1', 'm1', 'o.txt', 1, 'ab', 'text', 'text/plain', 'x')`,
	)
	indexes := func() string {
		return pairs(t, d, `SELECT name, 'x' FROM sqlite_master WHERE type = 'index' AND tbl_name = 'plan_discussion_messages' AND sql IS NOT NULL ORDER BY name`)["plan_discussion_one_answer"] +
			pairs(t, d, `SELECT name, 'x' FROM sqlite_master WHERE type = 'index' AND tbl_name = 'plan_discussion_messages' AND sql IS NOT NULL`)["plan_discussion_messages_request_key"]
	}
	if indexes() != "xx" {
		t.Fatal("setup: indexes missing")
	}
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, `SELECT id, status || '|' || text || '|' || version || '|' || details_json || '|' || request_key FROM plan_discussion_messages`)
	if got["m1"] != `FAILED|hello|3|{"a":"b"}|k1` {
		t.Errorf("row = %q", got["m1"])
	}
	if n := pairs(t, d, "SELECT id, message_id FROM plan_discussion_attachments")["a1"]; n != "m1" {
		t.Errorf("attachment message = %q", n)
	}
	if indexes() != "xx" {
		t.Error("indexes lost")
	}
	names := pairs(t, d, `SELECT name, 'x' FROM sqlite_master WHERE type = 'index' AND tbl_name = 'plan_discussion_messages'`)
	for _, n := range []string{"plan_discussion_messages_task", "plan_discussion_messages_sent"} {
		if names[n] == "" {
			t.Errorf("index %s lost", n)
		}
	}
	if fk := pairs(t, d, "SELECT 'n', count(*) FROM pragma_foreign_key_check")["n"]; fk != "0" {
		t.Errorf("foreign key violations: %s", fk)
	}
	execAll(t, d, "UPDATE plan_discussion_messages SET status = 'CANCELLED' WHERE id = 'm1'")
	if _, err := d.ExecContext(t.Context(), "UPDATE plan_discussion_messages SET status = 'BOGUS' WHERE id = 'm1'"); err == nil {
		t.Error("an unknown status is accepted")
	}
	if n := pairs(t, d, "SELECT id, message_id FROM agent_artifacts")["f1"]; n != "m1" {
		t.Errorf("artifact message = %q", n)
	}
	execAll(t, d, "DELETE FROM plan_discussion_messages WHERE id = 'm1'")
	if n := pairs(t, d, "SELECT 'n', count(*) FROM agent_artifacts WHERE message_id IS NULL")["n"]; n != "1" {
		t.Errorf("artifact SET NULL lost: %s rows detached", n)
	}
	if n := pairs(t, d, "SELECT 'n', count(*) FROM plan_discussion_attachments")["n"]; n != "0" {
		t.Errorf("attachment cascade lost: %s rows", n)
	}
}
