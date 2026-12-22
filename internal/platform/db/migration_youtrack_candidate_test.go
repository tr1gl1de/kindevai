package db

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

// KIN-589: a working YouTrack connection is untouched by the update, and nothing waits to replace it.
func TestMigrationYouTrackCandidateKeepsTheConnection(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	upTo := fstest.MapFS{}
	all := Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n < "0118" {
			b, err := fs.ReadFile(all, n)
			if err != nil {
				t.Fatal(err)
			}
			upTo[n] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := Migrate(ctx, d, upTo); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO youtrack_connection(id, base_url, updated_at, check_status)
		VALUES (1, 'https://acme.example', 'x', 'ok')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, d, all); err != nil {
		t.Fatal(err)
	}
	var url, status string
	var waiting int
	if err := d.QueryRowContext(ctx, `SELECT base_url, check_status, (SELECT COUNT(*) FROM youtrack_candidate)
		FROM youtrack_connection`).Scan(&url, &status, &waiting); err != nil || url != "https://acme.example" || status != "ok" || waiting != 0 {
		t.Fatalf("connection %q %q, waiting %d: %v", url, status, waiting, err)
	}
}
