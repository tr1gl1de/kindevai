package db

import "testing"

// KIN-688: copies read before links were kept start their pass over, or an unchanged issue would never get its links.
func TestMigrationYouTrackLinksRereadsTheCopies(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_youtrack_issue_links.sql")
	for _, q := range []string{
		`INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', 'x')`,
		`INSERT INTO project_youtrack(project_id, short_name, updated_at) VALUES ('p1', 'SHOP', 'x')`,
		`INSERT INTO youtrack_boards(project_id, short_name, cursor, pass_skip, pass_newest, ready_at, version) VALUES ('p1', 'SHOP', 7, 3, 9, 'x', 1)`,
		`INSERT INTO youtrack_issues(project_id, issue_id, number, summary, summary_fold, state, priority, assignee_login, assignee_name,
		 tags, updated, resolved, restricted) VALUES ('p1', 'SHOP-1', 1, 'A', 'a', 'Open', '', '', '', '[]', 1, 0, 0)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT cursor || '/' || pass_skip || '/' || pass_newest || ' ' || ready_at, (SELECT links FROM youtrack_issues) FROM youtrack_boards")
	if got["0/0/0 x"] != "[]" {
		t.Fatalf("after the migration: %v", got)
	}
}
