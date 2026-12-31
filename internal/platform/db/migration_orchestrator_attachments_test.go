package db

import "testing"

// Migration 0130 applies to a database that already holds chats: the messages stay as they are, a file is a draft or
// belongs to a message, and it goes with its message, its chat and its project.
func TestOrchestratorAttachmentsMigrationKeepsChats(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_orchestrator_attachments.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1', 'p1', 'x')",
		`INSERT INTO orchestrator_messages(id, session_id, project_id, role, author_id, text, created_at) VALUES
			('m1', 's1', 'p1', 'user', 'u1', 'first', 'x'), ('m2', 's1', 'p1', 'user', 'u1', 'second', 'x')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT id, text FROM orchestrator_messages"); got["m1"] != "first" || got["m2"] != "second" {
		t.Fatalf("messages %v", got)
	}
	const file = `INSERT INTO orchestrator_attachments(id, session_id, message_id, uploaded_by, name, size, content_type, kind, sha256, created_at)
		VALUES (?, 's1', ?, 'u1', 'a.png', 3, 'image/png', ?, 'aa', 'x')`
	for id, message := range map[string]any{"draft": nil, "sent1": "m1", "sent2": "m2"} {
		if _, err := d.ExecContext(t.Context(), file, id, message, "image"); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := d.ExecContext(t.Context(), file, "bad", nil, "binary"); err == nil {
		t.Fatal("a kind outside the list was stored")
	}
	if _, err := d.ExecContext(t.Context(), file, "lost", "no-such-message", "image"); err == nil {
		t.Fatal("a file of a message that does not exist was stored")
	}
	execAll(t, d, "DELETE FROM orchestrator_messages WHERE id = 'm1'") // what the history's retention does
	if left := pairs(t, d, "SELECT id, COALESCE(message_id, '') FROM orchestrator_attachments"); len(left) != 2 || left["sent2"] != "m2" || left["draft"] != "" {
		t.Fatalf("after the message %v", left)
	}
	execAll(t, d, "DELETE FROM projects")
	if left := pairs(t, d, "SELECT id, name FROM orchestrator_attachments"); len(left) != 0 {
		t.Fatalf("after the project %v", left)
	}
}
