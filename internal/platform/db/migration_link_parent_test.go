package db

import (
	"strings"
	"testing"
)

// KIN-687 AC1: the links on the boards survive the change; a card then has one parent at most.
func TestMigrationLinkParentKeepsLinks(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_tracker_link_parent.sql")
	run := func(q string) error { _, err := d.ExecContext(ctx, q); return err }
	for _, q := range []string{
		`INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', 'x')`,
		`INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES ('c1', 'p1', 'Backlog', 1, 'backlog', 'x')`,
		`INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at) VALUES
		 ('a', 'p1', 1, 'c1', 'a', 'A', 'x', 'x'), ('b', 'p1', 2, 'c1', 'b', 'B', 'x', 'x'), ('c', 'p1', 3, 'c1', 'c', 'C', 'x', 'x')`,
		`INSERT INTO tracker_links(from_issue, to_issue, kind, created_by, created_at) VALUES
		 ('b', 'a', 'blocks', 'user:u1', '2026-12-01'), ('a', 'b', 'relates', 'user:u2', '2026-12-02')`,
	} {
		if err := run(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT kind, from_issue || '>' || to_issue || ' ' || created_by || ' ' || created_at FROM tracker_links")
	if len(got) != 2 || got["blocks"] != "b>a user:u1 2026-12-01" || got["relates"] != "a>b user:u2 2026-12-02" {
		t.Fatalf("links after the migration = %v", got)
	}
	const add = "INSERT INTO tracker_links(from_issue, to_issue, kind, created_at) VALUES "
	if err := run(add + "('c', 'a', 'parent', 'x'), ('c', 'b', 'parent', 'x')"); err != nil {
		t.Fatalf("subtasks of one card: %v", err)
	}
	for what, row := range map[string]string{
		"a second parent":       "('b', 'a', 'parent', 'x')",
		"an unknown kind":       "('b', 'c', 'subtask', 'x')",
		"relates the wrong way": "('c', 'a', 'relates', 'x')",
		"a card with itself":    "('c', 'c', 'parent', 'x')",
	} {
		if err := run(add + row); err == nil || !strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Links go with their card.
	if err := run("DELETE FROM tracker_issues WHERE id = 'c'"); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT kind, to_issue FROM tracker_links WHERE kind = 'parent'"); len(got) != 0 {
		t.Errorf("links of a deleted card = %v", got)
	}
}
