package db

import "testing"

// KIN-479: the AI CLI's permission bypass is off for every autonomy setting saved before it existed, and no step's
// claim carries it; the switch takes only 0 or 1.
func TestBypassMigrationLeavesEverySettingOff(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_autonomy_bypass.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO agent_autonomy(project_id, repository, start, merge, merge_without_ci, release_pr, require_ci, set_by, set_at)
			VALUES ('p1', '', 1, 1, 0, 1, 0, 'owner', 'x'), ('p1', 'acme/app', 1, 0, 1, 0, 1, 'owner', 'x')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT repository, bypass_permissions FROM agent_autonomy")
	if got[""] != "0" || got["acme/app"] != "0" {
		t.Errorf("bypass after the migration: %v", got)
	}
	if def := pairs(t, d, "SELECT name, COALESCE(dflt_value, '') FROM pragma_table_info('workflow_steps')")["bypass"]; def != "0" {
		t.Errorf("workflow_steps.bypass default %q", def)
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE agent_autonomy SET bypass_permissions = 2"); err == nil {
		t.Error("a value other than 0 or 1 is accepted")
	}
}
