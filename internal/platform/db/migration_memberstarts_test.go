package db

import (
	"maps"
	"path/filepath"
	"testing"
)

// KIN-384: an update widens nothing (no project is decided) and holds the unfinished tasks plain members started.
func TestMemberStartsMigration(t *testing.T) {
	t.Parallel()
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	migrateBefore(t, d, "_member_starts.sql")
	task := func(id, state, by string) string {
		return `INSERT INTO tasks(id, project_id, title, state, created_by, created_at, updated_at, version) VALUES ('` + id + `', 'p1', 'T', '` +
			state + `', ` + by + `, '2026-12-01T00:00:00.000000000Z', 'x', 1)`
	}
	execAll(t, d,
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('o', 'owner', 'x', 'owner', 'x'), ('a', 'anna', 'x', 'user', 'x'), ('m', 'ivan', 'x', 'user', 'x'), ('r', 'removed', 'x', 'user', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'web', 'Web', 'x')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'a', 'project_admin', 'x'), ('p1', 'm', 'member', 'x')",
		task("owner", "READY", "'o'"), task("admin", "READY", "'a'"), task("member", "READY", "'m'"), task("failed", "FAILED", "'m'"),
		task("done", "COMPLETED", "'m'"), task("removed", "VERIFYING", "'r'"), task("nobody", "READY", "NULL"))
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT task_id, login FROM agent_autonomy_member_tasks"); !maps.Equal(got, map[string]string{"member": "ivan", "failed": "ivan", "removed": "removed"}) {
		t.Fatalf("held %v", got)
	}
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_member_starts UNION SELECT project_id, set_by FROM agent_autonomy_member_permits"); len(got) != 0 {
		t.Fatalf("decided by the update: %v", got)
	}
}
