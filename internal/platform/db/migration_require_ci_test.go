package db

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"testing"
)

// KIN-436: "require CI" is switched on only where the audit proves that the Owner switched "merge without CI" off
// (an autonomy.updated entry whose old value has it and whose new value has not). merge_without_ci = 0 alone is
// mostly the default: every save rewrites all switches. Every project whose behaviour changes gets one audit entry.
func TestRequireCIMigration(t *testing.T) {
	t.Parallel()
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	migrateBefore(t, d, "_require_ci.sql")
	row := func(project, repo, start, withoutCI string) string {
		return `INSERT INTO agent_autonomy(project_id, repository, start, merge, merge_without_ci, release_pr, set_by_id, set_by, set_at)
			VALUES ('` + project + `', '` + repo + `', ` + start + `, ` + start + `, ` + withoutCI + `, 0, 'o', 'owner', 'x')`
	}
	audit := func(project string, details map[string]string) string {
		b, err := json.Marshal(details)
		if err != nil {
			t.Fatal(err)
		}
		return `INSERT INTO audit_events(occurred_at, actor_type, actor_id, actor_label, kind, project_id, subject, details)
			VALUES (1, 'user', 'o', 'owner', 'autonomy.updated', '` + project + `', 'project:` + project + `', '` + string(b) + `')`
	}
	execAll(t, d,
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('o', 'owner', 'x', 'owner', 'x')",
		`INSERT INTO projects(id, slug, name, created_at) VALUES ('ask', 'a', 'A', 'x'), ('dflt', 'b', 'B', 'x'),
			('off', 'c', 'C', 'x'), ('again', 'd', 'D', 'x'), ('repo', 'e', 'E', 'x'), ('none', 'f', 'F', 'x'), ('on', 'g', 'G', 'x')`,
		// An all-zero "ask" row and a default row: merge_without_ci = 0 is no decision.
		row("ask", "", "0", "0"),
		row("dflt", "", "1", "0"), audit("dflt", map[string]string{"project": "ask → start + merge into dev"}),
		// An audited explicit off.
		row("off", "", "1", "0"),
		audit("off", map[string]string{"project": "ask → start + merge into dev + merge without CI"}),
		audit("off", map[string]string{"project": "start + merge into dev + merge without CI → start + merge into dev"}),
		// On → off → on: on now.
		row("again", "", "1", "1"),
		audit("again", map[string]string{"project": "ask → merge without CI"}),
		audit("again", map[string]string{"project": "merge without CI → ask"}),
		audit("again", map[string]string{"project": "ask → merge without CI"}),
		// A repository switched off among others, in the second part of a long list; acme/app2 only looks alike.
		row("repo", "", "1", "1"), row("repo", "acme/app", "1", "0"), row("repo", "acme/app2", "1", "0"),
		audit("repo", map[string]string{"repositories": "acme/lib: as the project → start", "repositories2": "acme/app: " +
			"start + merge into dev + merge without CI → start + merge into dev; acme/app2x: merge without CI → ask"}),
		// Merging without CI everywhere already: nothing changes.
		row("on", "", "1", "1"))
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT project_id || ':' || repository, CAST(require_ci AS TEXT) FROM agent_autonomy")
	want := map[string]string{"ask:": "0", "dflt:": "0", "off:": "1", "again:": "0", "repo:": "0", "repo:acme/app": "1",
		"repo:acme/app2": "0", "on:": "0"}
	if !maps.Equal(got, want) {
		t.Fatalf("require_ci %v, want %v", got, want)
	}
	notes := pairs(t, d, `SELECT project_id, json_extract(details, '$.requireCi') FROM audit_events
		WHERE kind = 'autonomy.ci_default_changed' AND actor_type = 'system' AND subject = 'project:' || project_id`)
	// Changed: a scope that neither merged without CI nor requires CI now. "off" keeps its behaviour by requiring CI,
	// "again" and "on" merged without CI before.
	wantNotes := map[string]string{"ask": "none", "dflt": "none", "repo": "acme/app", "none": "none"}
	if !maps.Equal(notes, wantNotes) {
		t.Fatalf("audit %v, want %v", notes, wantNotes)
	}
}
