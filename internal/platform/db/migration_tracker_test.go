package db

import (
	"database/sql"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// migrateBefore applies every embedded migration whose file name sorts before the first one ending in suffix, so
// a test can seed data in the schema a release before it had (independent of the migration's number).
func migrateBefore(t *testing.T, d *sql.DB, suffix string) {
	t.Helper()
	all := Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	upTo := fstest.MapFS{}
	found := false
	for _, n := range names {
		if strings.HasSuffix(n, suffix) {
			found = true
			break
		}
		b, err := fs.ReadFile(all, n)
		if err != nil {
			t.Fatal(err)
		}
		upTo[n] = &fstest.MapFile{Data: b}
	}
	if !found {
		t.Fatalf("no migration *%s", suffix)
	}
	if _, err := Migrate(t.Context(), d, upTo); err != nil {
		t.Fatal(err)
	}
}

// pairs reads a two-column query into a map.
func pairs(t *testing.T, d *sql.DB, q string) map[string]string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func execAll(t *testing.T, d *sql.DB, qs ...string) {
	t.Helper()
	for _, q := range qs {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// KIN-240 (RFC KB KIN-A-34 §8, owner decisions §12-1/2): the tracker migrations apply to a database with a YouTrack
// project and projects without YouTrack. The provider is backfilled from project_youtrack; every project gets the
// default columns and a unique key; only the manual tasks of local projects get cards (column by the task state),
// linked through tasks.local_issue_id; a BLOCKED task gets blocked_at = updated_at.
func TestTrackerMigrationsBackfillProvidersColumnsAndCards(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_tracker.sql")
	execAll(t, d,
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'max', 'x', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('yt', 'kin', 'Kindevai', '2026-01-01T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('lo', 'my-app', 'My app', '2026-01-02T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('l2', 'myapp', 'Clash', '2026-01-03T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('l3', '42-very-long-slug', 'Digits', '2026-01-04T00:00:00Z')",
		// l5 ("p-5") clashes with l4 ("p5"); its suffixed key P52 and its fallback P<rowid 52> are both taken by l6
		// ("p52"): it gets a random K key
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('l4', 'p5', 'P5', '2026-01-05T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('l6', 'p52', 'P52', '2026-01-05T00:00:01Z')",
		"INSERT INTO projects(rowid, id, slug, name, created_at) VALUES (52, 'l5', 'p-5', 'Clash too', '2026-01-06T00:00:00Z')",
		"INSERT INTO project_youtrack(project_id, short_name, updated_at) VALUES ('yt', 'KIN', 'x')",
		// a YouTrack task and a manual one in the YouTrack project: neither gets a card (decision §12-2)
		`INSERT INTO tasks(id, project_id, title, youtrack_issue, state, created_at, updated_at, version)
		 VALUES ('ty1', 'yt', 'From YouTrack', 'KIN-9', 'RUNNING', '2026-02-01T00:00:00Z', '2026-02-01T00:00:00Z', 1)`,
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('ty2', 'yt', 'Ad hoc', 'READY', '2026-02-02T00:00:00Z', '2026-02-02T00:00:00Z', 1)`,
		// manual tasks of a local project in several states
		`INSERT INTO tasks(id, project_id, title, state, created_by, created_at, updated_at, version)
		 VALUES ('t1', 'lo', 'First', 'COMPLETED', 'u1', '2026-03-01T00:00:00Z', '2026-03-02T00:00:00Z', 2)`,
		`INSERT INTO tasks(id, project_id, title, state, block_reason, blocked_from, created_at, updated_at, version)
		 VALUES ('t2', 'lo', 'Second', 'BLOCKED', 'runner', 'RUNNING', '2026-03-03T00:00:00Z', '2026-03-04T00:00:00Z', 3)`,
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('t3', 'lo', 'Third', 'VERIFYING', '2026-03-05T00:00:00Z', '2026-03-05T00:00:00Z', 1)`,
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('t4', 'lo', 'Fourth', 'CREATED', '2026-03-06T00:00:00Z', '2026-03-06T00:00:00Z', 1)`,
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('t5', 'lo', 'Fifth', 'ANALYZING', '2026-03-07T00:00:00Z', '2026-03-07T00:00:00Z', 1)`,
		// a legacy row with an empty title still gets a card
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('t6', 'lo', '', 'CANCELLED', '2026-03-08T00:00:00Z', '2026-03-08T00:00:00Z', 1)`,
	)
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}

	settings := pairs(t, d, "SELECT project_id, provider || ':' || key FROM tracker_settings")
	want := map[string]string{
		"yt": "youtrack:KIN", "lo": "local:MYAPP", "l2": "local:MYAPP2", "l3": "local:P42VERYLON",
	}
	for id, w := range want {
		if settings[id] != w {
			t.Errorf("settings of %s = %v, want %v", id, settings[id], w)
		}
	}

	if k := settings["l5"]; !strings.HasPrefix(k, "local:K") || len(k) != len("local:K")+9 {
		t.Errorf("a project whose keys all clash = %q, want a random K key", k)
	}
	var columns int
	if err := d.QueryRowContext(ctx, `SELECT count(*) FROM tracker_columns`).Scan(&columns); err != nil || columns != 7*6 {
		t.Fatalf("columns = %d (%v), want 6 per project", columns, err)
	}
	var cats string
	if err := d.QueryRowContext(ctx, `SELECT group_concat(category || ':' || name, ',') FROM
		(SELECT category, name FROM tracker_columns WHERE project_id = 'lo' ORDER BY position)`).Scan(&cats); err != nil {
		t.Fatal(err)
	}
	if cats != "backlog:Backlog,todo:To do,in_progress:In progress,review:Review,blocked:Blocked,done:Done" {
		t.Fatalf("default columns = %s", cats)
	}

	// cards: numbered by creation, column by state, linked to their task
	got := pairs(t, d, `SELECT t.id, i.number || ':' || c.category || ':' || i.title || ':' || i.assignee
		FROM tasks t JOIN tracker_issues i ON i.id = t.local_issue_id JOIN tracker_columns c ON c.id = i.column_id`)
	wantCards := map[string]string{"t1": "1:done:First:agent", "t2": "2:blocked:Second:agent",
		"t3": "3:review:Third:agent", "t4": "4:todo:Fourth:agent", "t5": "5:in_progress:Fifth:agent",
		"t6": "6:done:(untitled):agent"}
	if len(got) != len(wantCards) {
		t.Fatalf("cards = %v, want %v", got, wantCards)
	}
	for id, w := range wantCards {
		if got[id] != w {
			t.Errorf("card of %s = %q, want %q", id, got[id], w)
		}
	}
	var next int
	if err := d.QueryRowContext(ctx, "SELECT next_seq FROM tracker_settings WHERE project_id = 'lo'").Scan(&next); err != nil || next != 7 {
		t.Fatalf("next_seq = %d (%v), want 7", next, err)
	}
	var blockedAt sql.NullString
	if err := d.QueryRowContext(ctx, "SELECT blocked_at FROM tasks WHERE id = 't2'").Scan(&blockedAt); err != nil ||
		blockedAt.String != "2026-03-04T00:00:00Z" {
		t.Fatalf("blocked_at = %v (%v)", blockedAt, err)
	}
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM tasks WHERE blocked_at IS NOT NULL").Scan(&next); err != nil || next != 1 {
		t.Fatalf("tasks with blocked_at = %d (%v), want 1", next, err)
	}

	// a card has at most one workflow task
	if _, err := d.ExecContext(ctx, "UPDATE tasks SET local_issue_id = (SELECT local_issue_id FROM tasks WHERE id = 't1') WHERE id = 't3'"); err == nil {
		t.Fatal("two tasks share a card")
	}
	// a card's column belongs to its own project
	if _, err := d.ExecContext(ctx, `UPDATE tracker_issues SET column_id = (SELECT id FROM tracker_columns WHERE project_id = 'yt' LIMIT 1)
		WHERE project_id = 'lo'`); err == nil {
		t.Fatal("a card moved to another project's column")
	}
	// deleting the project removes its board
	execAll(t, d, "DELETE FROM tasks WHERE project_id = 'lo'", "DELETE FROM projects WHERE id = 'lo'")
	if err := d.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM tracker_issues) + (SELECT count(*) FROM tracker_settings WHERE project_id = 'lo')").Scan(&next); err != nil || next != 0 {
		t.Fatalf("left %d rows of a deleted project (%v)", next, err)
	}
}

// The backfill is idempotent: running its statements again (e.g. a restored backup re-migrated) adds nothing.
func TestTrackerBackfillIsIdempotent(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_tracker.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('lo', 'demo', 'Demo', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		 VALUES ('t1', 'lo', 'One', 'READY', '2026-03-01T00:00:00Z', '2026-03-01T00:00:00Z', 1)`)
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	backfill := backfillSQL(t)
	execAll(t, d, backfill, backfill)
	var settings, columns, issues, next int
	if err := d.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM tracker_settings), (SELECT count(*) FROM tracker_columns),
		(SELECT count(*) FROM tracker_issues), (SELECT next_seq FROM tracker_settings)`).Scan(&settings, &columns, &issues, &next); err != nil {
		t.Fatal(err)
	}
	if settings != 1 || columns != 6 || issues != 1 || next != 2 {
		t.Fatalf("after re-running the backfill: settings %d columns %d issues %d next %d", settings, columns, issues, next)
	}
}

// backfillSQL is the data part of the tasks/issue-ref migration (after its "-- backfill" marker).
func backfillSQL(t *testing.T) string {
	t.Helper()
	names, err := fs.Glob(Migrations(), "*_tasks_issue_ref.sql")
	if err != nil || len(names) != 1 {
		t.Fatalf("tasks_issue_ref migration: %v %v", names, err)
	}
	b, err := fs.ReadFile(Migrations(), names[0])
	if err != nil {
		t.Fatal(err)
	}
	_, data, ok := strings.Cut(string(b), "-- backfill\n")
	if !ok {
		t.Fatal("no -- backfill marker")
	}
	return "PRAGMA defer_foreign_keys = ON;\n" + data
}
