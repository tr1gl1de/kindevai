package db

import (
	"io/fs"
	"maps"
	"strings"
	"testing"
)

// KIN-296: tasks created on the Tasks page between the tracker migration and this one get their card, once; tasks
// that lost their card on purpose and projects with tasks from YouTrack stay as they are.
func TestTaskCardsMigrationGivesCardsToLaterManualTasks(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_task_cards.sql")
	task := func(id, project, state, createdAt string) string {
		return `INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES ('` + id + `', '` +
			project + `', 'Task ` + id + `', '` + state + `', '` + createdAt + `', '` + createdAt + `', 1)`
	}
	const later = "2099-01-01T00:00:0" // after the tracker migration ran
	execAll(t, d,
		`INSERT INTO projects(id, slug, name, created_at) VALUES ('lo', 'shop', 'Shop', 'x'), ('new', 'sh-op', 'Never opened', 'x'),
			('yt', 'kin', 'YouTrack', 'x'), ('yn', 'kin-two', 'YouTrack, never opened', 'x')`,
		"INSERT INTO project_youtrack(project_id, short_name, updated_at) VALUES ('yt', 'KIN', 'x'), ('yn', 'KT', 'x')",
		`INSERT INTO tracker_settings(project_id, provider, key, next_seq, updated_at) VALUES ('lo', 'local', 'SHOP', 5, 'x'),
			('yt', 'youtrack', 'KIN', 1, 'x')`,
		`INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES
			('c0', 'lo', 'Ideas', 0, 'backlog', 'x'), ('c1', 'lo', 'Next', 1, 'todo', 'x'), ('c2', 'lo', 'Ready', 2, 'done', 'x')`,
		`INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at) VALUES
			('i1', 'lo', 4, 'c1', 'zz', 'A card', 'x', 'x')`,
		task("new1", "lo", "CREATED", later+"1Z"),
		task("new2", "lo", "CREATED", later+"2Z"),
		task("done", "lo", "COMPLETED", later+"3Z"),
		task("held", "lo", "RUNNING", later+"4Z"), // the board has no such column: the first one
		task("first", "new", "CREATED", later+"1Z"),
		task("ty", "yt", "CREATED", later+"1Z"), task("tn", "yn", "CREATED", later+"1Z"),
		// no card on purpose: an old task, runs of a card, a run whose card was deleted
		task("old", "lo", "COMPLETED", "2020-01-01T00:00:00Z"),
		task("run", "lo", "CANCELLED", later+"5Z"), task("noted", "lo", "COMPLETED", later+"5Z"),
		task("gone", "lo", "COMPLETED", later+"5Z"),
		"INSERT INTO tracker_issue_events(issue_id, at, field, new) VALUES ('i1', 'x', 'run', 'run')",
		"INSERT INTO tracker_comments(id, issue_id, author_kind, task_id, body, created_at) VALUES ('m1', 'i1', 'agent', 'noted', 'Done', 'x')",
		`INSERT INTO audit_events(occurred_at, actor_type, actor_id, actor_label, kind, project_id, subject, details)
			VALUES (1, 'user', 'u1', 'max', 'tracker.run_started', 'lo', 'issue:i9', '{"issue":"SHOP-3","task":"gone"}')`,
	)
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	const cards = `SELECT t.id, s.key || '-' || i.number || ':' || c.name || ':' || i.title || ':' || i.assignee
		FROM tasks t JOIN tracker_issues i ON i.id = t.local_issue_id JOIN tracker_columns c ON c.id = i.column_id
		JOIN tracker_settings s ON s.project_id = i.project_id AND s.provider = 'local'`
	want := map[string]string{"new1": "SHOP-5:Next:Task new1:agent", "new2": "SHOP-6:Next:Task new2:agent",
		"done": "SHOP-7:Ready:Task done:agent", "held": "SHOP-8:Ideas:Task held:agent"}
	got := pairs(t, d, cards)
	first := got["first"]
	delete(got, "first")
	if !maps.Equal(got, want) {
		t.Errorf("cards = %v, want %v", got, want)
	}
	if !strings.HasPrefix(first, "K") || !strings.HasSuffix(first, "-1:To do:Task first:agent") { // SHOP is taken
		t.Errorf("card in a project whose board was never opened = %q", first)
	}
	var order string
	if err := d.QueryRowContext(ctx, `SELECT group_concat(number, ' ') FROM (SELECT number FROM tracker_issues
		WHERE column_id = 'c1' ORDER BY rank)`).Scan(&order); err != nil || order != "4 5 6" {
		t.Errorf("cards of the column = %q (%v), want the new ones at the end", order, err)
	}
	const counters = "SELECT project_id, next_seq || ':' || board_version FROM tracker_settings"
	if c := pairs(t, d, counters); c["lo"] != "9:2" || c["new"] != "2:2" || c["yt"] != "1:1" || len(c) != 3 {
		t.Errorf("counters = %v", c)
	}

	// Running it again (a restored copy migrated again) adds nothing.
	before, versions := pairs(t, d, cards), pairs(t, d, counters)
	names, err := fs.Glob(Migrations(), "*_task_cards.sql")
	if err != nil || len(names) != 1 {
		t.Fatal(names, err)
	}
	b, err := fs.ReadFile(Migrations(), names[0])
	if err != nil {
		t.Fatal(err)
	}
	execAll(t, d, string(b))
	if after := pairs(t, d, cards); !maps.Equal(before, after) {
		t.Errorf("after a second run: %v, want %v", after, before)
	}
	if after := pairs(t, d, counters); !maps.Equal(versions, after) {
		t.Errorf("counters after a second run: %v, want %v", after, versions)
	}
}
