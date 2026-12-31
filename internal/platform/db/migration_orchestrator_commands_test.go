package db

import "testing"

// A chat written before the commands keeps its messages, and none of them is a command.
func TestOrchestratorCommandsMigrationKeepsMessages(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_orchestrator_commands.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1', 'p1', 'x')",
		`INSERT INTO orchestrator_messages(id, session_id, project_id, role, author_id, text, created_at) VALUES
			('m1', 's1', 'p1', 'user', 'u1', '/clear', 'x'), ('m2', 's1', 'p1', 'assistant', '', 'ok', 'x')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT id, text || '|' || command FROM orchestrator_messages"); got["m1"] != "/clear|" || got["m2"] != "ok|" {
		t.Fatalf("messages %v", got)
	}
	execAll(t, d, `INSERT INTO orchestrator_messages(id, session_id, project_id, role, author_id, text, created_at, command)
		VALUES ('m3', 's1', 'p1', 'user', 'u1', '/help', 'x', 'help')`)
	if got := pairs(t, d, "SELECT id, command FROM orchestrator_messages WHERE command <> ''"); len(got) != 1 || got["m3"] != "help" {
		t.Fatalf("commands %v", got)
	}
}
