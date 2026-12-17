package db

import "testing"

// KIN-510: the agent settings tables of 0098 are gone after migrating, with their index; the data of a database that
// had them (seen reports, approvals) does not stop the migration.
func TestDropAgentSettingsMigrationRemovesTables(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_drop_agent_settings.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'p1', 'P', '2026-01-01T00:00:00Z')",
		"INSERT INTO agent_settings_seen(project_id, repository, runner_id, report, seen_at) VALUES ('p1', 'a/b', 'r1', '{}', 'x')")
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRowContext(t.Context(),
		"SELECT count(*) FROM sqlite_master WHERE name LIKE 'agent_settings%'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d agent_settings objects left", n)
	}
}
