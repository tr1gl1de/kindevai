package db

import (
	"path/filepath"
	"testing"
)

// An update decides nothing: no project has a row, which reads as "the runner may install a missing SDK" (the
// default), and only 0 or 1 can ever be stored.
func TestProjectSDKInstallMigration(t *testing.T) {
	t.Parallel()
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	migrateBefore(t, d, "_project_sdk_install.sql")
	execAll(t, d, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'web', 'Web', 'x')")
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_sdk_install"); len(got) != 0 {
		t.Fatalf("decided by the update: %v", got)
	}
	if _, err := d.ExecContext(t.Context(), "INSERT INTO project_sdk_install(project_id, enabled) VALUES ('p1', 2)"); err == nil {
		t.Fatal("enabled 2 was stored")
	}
	execAll(t, d, "INSERT INTO project_sdk_install(project_id, enabled, set_by) VALUES ('p1', 0, 'owner')",
		"DELETE FROM projects WHERE id = 'p1'")
	if got := pairs(t, d, "SELECT project_id, set_by FROM project_sdk_install"); len(got) != 0 {
		t.Fatalf("the setting outlived its project: %v", got)
	}
}
