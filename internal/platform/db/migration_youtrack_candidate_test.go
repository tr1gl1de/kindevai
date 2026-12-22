package db

import (
	"database/sql"
	"io/fs"
	"testing"
	"testing/fstest"
)

// openBefore is a database as it was before the migration numbered version.
func openBefore(t *testing.T, version string) *sql.DB {
	t.Helper()
	d := openTemp(t)
	upTo := fstest.MapFS{}
	all := Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n < version {
			b, err := fs.ReadFile(all, n)
			if err != nil {
				t.Fatal(err)
			}
			upTo[n] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := Migrate(t.Context(), d, upTo); err != nil {
		t.Fatal(err)
	}
	return d
}

// KIN-589: a working YouTrack connection is untouched by the update, and nothing waits to replace it.
func TestMigrationYouTrackCandidateKeepsTheConnection(t *testing.T) {
	t.Parallel()
	d := openBefore(t, "0118")
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, `INSERT INTO youtrack_connection(id, base_url, updated_at, check_status)
		VALUES (1, 'https://acme.example', 'x', 'ok')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	var url, status string
	var waiting int
	if err := d.QueryRowContext(ctx, `SELECT base_url, check_status, (SELECT COUNT(*) FROM youtrack_candidate)
		FROM youtrack_connection`).Scan(&url, &status, &waiting); err != nil || url != "https://acme.example" || status != "ok" || waiting != 0 {
		t.Fatalf("connection %q %q, waiting %d: %v", url, status, waiting, err)
	}
}

// KIN-613: the same for the GitHub App.
func TestMigrationGitHubCandidateKeepsTheApp(t *testing.T) {
	t.Parallel()
	d := openBefore(t, "0119")
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, `INSERT INTO github_app(id, app_id, updated_at, check_status) VALUES (1, 42, 'x', 'ok')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	var id, waiting int
	var status string
	if err := d.QueryRowContext(ctx, `SELECT app_id, check_status, (SELECT COUNT(*) FROM github_candidate)
		FROM github_app`).Scan(&id, &status, &waiting); err != nil || id != 42 || status != "ok" || waiting != 0 {
		t.Fatalf("app %d %q, waiting %d: %v", id, status, waiting, err)
	}
}
