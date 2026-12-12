package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// AC (KIN-245, board screen in the visual suite): the demo's Acme Payments board has cards in every default column
// with labels, people and the agent as assignees, a blocker link, a blocked note, and an "In progress" column over
// its WIP limit, so the board shows each card element and the WIP warning.
func TestDemoSeedHasABoard(t *testing.T) {
	t.Parallel()
	dir := demoTemplate.copy(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	got := queryText(t, d, `SELECT c.category, count(i.id), coalesce(c.wip_limit, 0) FROM tracker_columns c
		JOIN projects p ON p.id = c.project_id AND p.slug = 'acme-payments'
		LEFT JOIN tracker_issues i ON i.column_id = c.id GROUP BY c.id ORDER BY c.position`)
	want := "backlog 2 0\ntodo 3 0\nin_progress 3 2\nreview 1 0\nblocked 1 0\ndone 2 0\n"
	if got != want {
		t.Fatalf("board columns (category, cards, WIP limit):\n%s\nwant:\n%s", got, want)
	}
	checks := map[string]string{
		"SELECT count(*) FROM tracker_links WHERE kind = 'blocks'":                   "2\n",
		"SELECT count(*) FROM tracker_issues WHERE blocked_note != ''":               "1\n",
		"SELECT count(*) FROM tracker_issues WHERE assignee = 'agent'":               "4\n",
		"SELECT count(*) FROM tracker_issues WHERE assignee GLOB 'user:*'":           "6\n",
		"SELECT count(DISTINCT label_id) FROM tracker_issue_labels":                  "4\n",
		"SELECT count(*) FROM tracker_issues WHERE priority IN ('critical', 'high')": "3\n",
		"SELECT count(*) FROM tracker_issues WHERE estimate_minutes IS NOT NULL":     "8\n",
	}
	for q, want := range checks {
		if got := queryText(t, d, q); got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
}

// AC (KIN-246, card screen in the visual suite): one demo card has the whole card page — a previous run whose task
// exists, comments by people and the agent, a file, a link — and nothing on the board happens after the seed's now.
func TestDemoSeedHasACardWithAStory(t *testing.T) {
	t.Parallel()
	dir := demoTemplate.copy(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	card := "(SELECT id FROM tracker_issues WHERE title = 'Show refund status on the order page')"
	for q, want := range map[string]string{
		"SELECT t.title, t.state FROM tracker_issue_events e JOIN tasks t ON t.id = e.new WHERE e.field = 'run' AND e.issue_id = " + card: "Show refund status on the order page COMPLETED\n",
		"SELECT author_kind, count(*) FROM tracker_comments WHERE issue_id = " + card + " GROUP BY 1 ORDER BY 1":                          "agent 1\nuser 2\n",
		"SELECT name FROM tracker_attachments WHERE issue_id = " + card:                                                                   "decline-reasons.md\n",
		"SELECT count(*) FROM tracker_issue_events WHERE at > (SELECT max(last_seen_at) FROM alerts)":                                     "0\n",
	} {
		if got := queryText(t, d, q); got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
}

// KIN-253: a demo keeps its files on any day. Its data has the seed's dates, so by the wall clock the retention of a real
// installation would remove them when the server starts (from 30 days after the visual suite's pinned "now").
func TestDemoKeepsItsFilesOnAnyDay(t *testing.T) {
	t.Parallel()
	dir := demoTemplate.copy(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"tracker_attachments", "plan_discussion_attachments", "agent_artifacts"} {
		res, err := d.ExecContext(t.Context(), "UPDATE "+table+" SET created_at = '2020' || substr(created_at, 5)")
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatalf("the demo has no %s", table)
		}
	}
	const live = `SELECT (SELECT count(*) FROM tracker_attachments WHERE purged_at IS NULL),
		(SELECT count(*) FROM plan_discussion_attachments WHERE purged_at IS NULL), (SELECT count(*) FROM agent_artifacts)`
	before := queryText(t, d, live)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	base, stop := startServe(t, dir)
	signInDemo(t, base)
	stop()
	d, err = sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if after := queryText(t, d, live); after != before {
		t.Fatalf("files after a start %q, want %q", after, before)
	}
}
