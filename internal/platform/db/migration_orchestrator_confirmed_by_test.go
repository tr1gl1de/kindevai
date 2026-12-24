package db

import (
	"maps"
	"testing"
)

// KIN-592: actions of the previous version keep their content; who confirmed them reads as not recorded.
func TestOrchestratorConfirmedByMigrationKeepsOldRows(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_orchestrator_confirmed_by.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'a', 'A', 'x')",
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1', 'p1', 'x')",
		`INSERT INTO orchestrator_actions(id, session_id, project_id, type, status, reason, payload_hash, payload, actor_id, created_at)
			VALUES ('a1', 's1', 'p1', 'create_task', 'accepted', 'needs_confirmation', 'h', '{}', 'u1', 'x')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got, want := pairs(t, d, "SELECT id, status || '|' || reason || '|' || actor_id || '|' || confirmed_by || '|' || confirmed_at FROM orchestrator_actions"),
		map[string]string{"a1": "accepted|needs_confirmation|u1||"}; !maps.Equal(got, want) {
		t.Errorf("actions %v, want %v", got, want)
	}
}
