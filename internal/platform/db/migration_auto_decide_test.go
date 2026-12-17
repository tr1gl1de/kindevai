package db

import "testing"

// KIN-482: taking the agent's recommended option is off for every autonomy setting saved before it existed, every
// earlier decision request was answered by a person, and both switches take only 0 or 1.
func TestAutoDecideMigrationLeavesEverySettingOff(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_auto_decide.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO agent_autonomy(project_id, repository, start, merge, merge_without_ci, release_pr, require_ci,
			bypass_permissions, set_by, set_at) VALUES ('p1', '', 1, 1, 0, 1, 0, 1, 'owner', 'x')`,
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT repository, auto_decide FROM agent_autonomy"); got[""] != "0" {
		t.Errorf("auto_decide after the migration: %v", got)
	}
	if def := pairs(t, d, "SELECT name, COALESCE(dflt_value, '') FROM pragma_table_info('decision_requests')")["auto"]; def != "0" {
		t.Errorf("decision_requests.auto default %q", def)
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE agent_autonomy SET auto_decide = 2"); err == nil {
		t.Error("a value other than 0 or 1 is accepted")
	}
}
