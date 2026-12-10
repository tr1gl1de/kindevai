package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// AC (KIN-219): the demo shows GitHub runners in every state the UI explains — busy and idle ones, a runner the
// governor suspended for memory pressure (with its decisions), one the Owner stopped, one on an offline server and
// a failed one — so the list, the runner page and the Overview tile have something real to show.
func TestDemoSeedHasGitHubRunners(t *testing.T) {
	t.Parallel()
	dir := demoTemplate.copy(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	got := queryText(t, d, `SELECT r.hostname, g.repo_full_name, g.actual, coalesce(g.reason, ''), g.manual_off FROM ghrunners g
		JOIN runners r ON r.id = g.node_id ORDER BY g.name`)
	want := "" +
		"build-01 acme-payments/payments-api busy  0\n" +
		"build-01 acme-payments/payments-api idle  0\n" +
		"build-01 acme-payments/checkout-web idle  0\n" +
		"build-01 nimbus-data/ingest-pipeline suspended memory_pressure 0\n" +
		"build-01 atlas-mobile/atlas-app disabled manual 1\n" +
		"win-ws-07 atlas-mobile/atlas-app offline connectivity 0\n" +
		"win-ws-07 acme-payments/checkout-web failed image_pull_failed 0\n"
	if got != want {
		t.Fatalf("GitHub runners:\n%s\nwant:\n%s", got, want)
	}
	if n := queryText(t, d, "SELECT count(*) FROM ghrunner_decisions"); n != "3\n" {
		t.Fatalf("governor decisions: %q, want 3", n)
	}
}
