package db

import (
	"maps"
	"path/filepath"
	"testing"
)

// KIN-436: a stored setting without "merge without CI" becomes "require CI"; one with it, and projects without a
// setting, get the new default (no CI required).
func TestRequireCIMigration(t *testing.T) {
	t.Parallel()
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	migrateBefore(t, d, "_require_ci.sql")
	row := func(project, repo, withoutCI string) string {
		return `INSERT INTO agent_autonomy(project_id, repository, start, merge, merge_without_ci, release_pr, set_by_id, set_by, set_at)
			VALUES ('` + project + `', '` + repo + `', 1, 1, ` + withoutCI + `, 0, 'o', 'owner', 'x')`
	}
	execAll(t, d,
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('o', 'owner', 'x', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'a', 'A', 'x'), ('p2', 'b', 'B', 'x'), ('p3', 'c', 'C', 'x')",
		row("p1", "", "0"), row("p1", "acme/lab", "1"), row("p2", "", "1"))
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT project_id || ':' || repository, CAST(require_ci AS TEXT) FROM agent_autonomy")
	if want := map[string]string{"p1:": "1", "p1:acme/lab": "0", "p2:": "0"}; !maps.Equal(got, want) {
		t.Fatalf("require_ci %v, want %v", got, want)
	}
}
