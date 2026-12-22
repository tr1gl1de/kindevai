package db

import (
	"maps"
	"testing"
)

// KIN-572: chats and actions written by the previous version keep their content and read with empty new columns.
func TestOrchestratorOutcomesMigrationKeepsOldRows(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_orchestrator_outcomes.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'a', 'A', 'x')",
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1', 'p1', 'x')",
		`INSERT INTO orchestrator_messages(id, session_id, project_id, role, text, idem_key, created_at) VALUES
			('m1', 's1', 'p1', 'system', 'Add login: merged (PR #5)', 'task/t1/merged/v3', 'x'), ('m2', 's1', 'p1', 'user', 'hi', NULL, 'x')`,
		`INSERT INTO orchestrator_actions(id, session_id, project_id, type, status, payload_hash, payload, actor_id, created_at, result)
			VALUES ('a1', 's1', 'p1', 'create_task', 'applied', 'h', '{}', 'u1', 'x', 'r')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got, want := pairs(t, d, "SELECT id, text || '|' || code || '|' || params FROM orchestrator_messages"),
		map[string]string{"m1": "Add login: merged (PR #5)||", "m2": "hi||"}; !maps.Equal(got, want) {
		t.Errorf("messages %v, want %v", got, want)
	}
	if got, want := pairs(t, d, "SELECT id, status || '|' || result || '|' || task_id FROM orchestrator_actions"),
		map[string]string{"a1": "applied|r|"}; !maps.Equal(got, want) {
		t.Errorf("actions %v, want %v", got, want)
	}
}
