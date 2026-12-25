package db

import (
	"maps"
	"testing"
)

// KIN-652: the project chats of the previous version keep every row, their order and their cursors; a conversation may
// now be a person's own.
func TestOrchestratorMainChatMigrationKeepsProjectChats(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_orchestrator_main_chat.sql")
	execAll(t, d,
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'a', 'A', 'x')",
		"INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1', 'p1', 'x')",
		`INSERT INTO orchestrator_messages(seq, id, session_id, project_id, role, author_id, text, idem_key, created_at, answers_up_to, code, params, request_key)
			VALUES (4, 'm4', 's1', 'p1', 'user', 'u1', 'hi', 'k', 'x', 0, '', '', 'rk'), (9, 'm9', 's1', 'p1', 'assistant', '', 'yo', NULL, 'x', 4, 'stopped', '{}', NULL)`,
		`INSERT INTO orchestrator_actions(seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at, result, task_id, confirmed_by, confirmed_at)
			VALUES (7, 'a7', 's1', 'p1', 'm4', 'create_task', 'applied', 'r', 'h', '{}', 'u1', 'x', 'res', 't1', 'u1', 'y')`,
		"DELETE FROM orchestrator_messages WHERE seq = 9",
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]map[string]string{
		"SELECT id, chat || '|' || project_id || '|' || COALESCE(owner_id, '') || '|' || seq || '|' || text || '|' || idem_key || '|' || request_key || '|' || projects FROM orchestrator_messages": {"m4": "p1|p1||4|hi|k|rk|"},
		"SELECT id, chat || '|' || seq || '|' || result || '|' || task_id || '|' || confirmed_by || '|' || confirmed_at FROM orchestrator_actions":                                                  {"a7": "p1|7|res|t1|u1|y"},
		"SELECT id, project_id || '|' || COALESCE(user_id, '') FROM orchestrator_sessions":                                                                                                          {"s1": "p1|"},
	} {
		if got := pairs(t, d, query); !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", query, got, want)
		}
	}
	// A cursor is never used again, even one whose row retention removed.
	execAll(t, d, `INSERT INTO orchestrator_messages(id, session_id, project_id, role, text, created_at) VALUES ('m10', 's1', 'p1', 'user', 't', 'x')`)
	if got := pairs(t, d, "SELECT id, CAST(seq AS TEXT) FROM orchestrator_messages WHERE id = 'm10'"); got["m10"] != "10" {
		t.Errorf("seq %v, want 10", got)
	}
	// A person's own conversation: one per person, gone with the account; a row belongs to a project or to a person.
	execAll(t, d,
		"INSERT INTO orchestrator_sessions(id, user_id, created_at) VALUES ('s2', 'u1', 'x')",
		`INSERT INTO orchestrator_messages(id, session_id, owner_id, role, text, created_at) VALUES ('own', 's2', 'u1', 'user', 't', 'x')`,
		`INSERT INTO orchestrator_actions(id, session_id, owner_id, type, status, payload_hash, payload, actor_id, created_at)
			VALUES ('ownact', 's2', 'u1', 'unknown', 'rejected', 'h', '', 'u1', 'x')`,
	)
	for _, bad := range []string{
		"INSERT INTO orchestrator_sessions(id, user_id, created_at) VALUES ('s3', 'u1', 'x')",
		"INSERT INTO orchestrator_sessions(id, created_at) VALUES ('s4', 'x')",
		`INSERT INTO orchestrator_messages(id, session_id, role, text, created_at) VALUES ('none', 's2', 'user', 't', 'x')`,
		`INSERT INTO orchestrator_messages(id, session_id, project_id, owner_id, role, text, created_at) VALUES ('both', 's2', 'p1', 'u1', 'user', 't', 'x')`,
	} {
		if _, err := d.ExecContext(t.Context(), bad); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
	execAll(t, d, "DELETE FROM users WHERE id = 'u1'")
	if got := pairs(t, d, `SELECT id, id FROM orchestrator_sessions UNION ALL SELECT id, id FROM orchestrator_messages WHERE owner_id IS NOT NULL
		UNION ALL SELECT id, id FROM orchestrator_actions WHERE owner_id IS NOT NULL`); !maps.Equal(got, map[string]string{"s1": "s1"}) {
		t.Errorf("left after the account was deleted: %v", got)
	}
}
