package db

import (
	"io/fs"
	"testing"
)

// An update decides nothing: no project has a row, which reads as "the runner may install a missing SDK" (the
// default), and only 0 or 1 can ever be stored.
//
// The migration only adds a table that refers to projects and users by id, so the test runs its file alone on
// those two tables instead of the whole chain: TestEmbeddedMigrationsApply already applies it in its place, and
// one more full chain under -race costs this package time it does not have (the CI limit is 5 minutes).
func TestProjectSDKInstallMigration(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	names, err := fs.Glob(Migrations(), "*_project_sdk_install.sql")
	if err != nil || len(names) != 1 {
		t.Fatalf("the migration's file: %v, %v", names, err)
	}
	migration, err := fs.ReadFile(Migrations(), names[0])
	if err != nil {
		t.Fatal(err)
	}
	execAll(t, d, "CREATE TABLE users (id TEXT PRIMARY KEY) STRICT",
		"CREATE TABLE projects (id TEXT PRIMARY KEY) STRICT",
		"INSERT INTO users(id) VALUES ('u1')",
		"INSERT INTO projects(id) VALUES ('p1')",
		string(migration))
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_sdk_install"); len(got) != 0 {
		t.Fatalf("decided by the update: %v", got)
	}
	if _, err := d.ExecContext(t.Context(), "INSERT INTO project_sdk_install(project_id, enabled) VALUES ('p1', 2)"); err == nil {
		t.Fatal("enabled 2 was stored")
	}
	execAll(t, d, "INSERT INTO project_sdk_install(project_id, enabled, set_by_id, set_by) VALUES ('p1', 0, 'u1', 'owner')",
		"DELETE FROM users WHERE id = 'u1'")
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_sdk_install WHERE set_by_id IS NULL"); got["p1"] != "owner" {
		t.Fatalf("the setting did not outlive the user who set it: %v", got)
	}
	execAll(t, d, "DELETE FROM projects WHERE id = 'p1'")
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_sdk_install"); len(got) != 0 {
		t.Fatalf("the setting outlived its project: %v", got)
	}
}
