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
