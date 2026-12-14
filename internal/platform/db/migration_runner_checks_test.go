package db

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// KIN-289 AC 6: runners that work keep working (legacy), pending ones count as new, and the configuration revision grows
// so that every runner receives the decision.
func TestRunnerChecksMigrationKeepsWorkingRunners(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	all := Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before, found := fstest.MapFS{}, false
	for _, n := range names {
		if strings.Contains(n, "_network_runner_checks") {
			found = true
			break
		}
		b, err := fs.ReadFile(all, n)
		if err != nil {
			t.Fatal(err)
		}
		before[n] = &fstest.MapFile{Data: b}
	}
	if !found {
		t.Fatal("migration not found")
	}
	if _, err := Migrate(ctx, d, before); err != nil {
		t.Fatal(err)
	}
	for i, st := range []string{"pending", "approved", "disabled"} {
		if _, err := d.ExecContext(ctx, `INSERT INTO runners (id, public_key, fingerprint, hostname, os, arch, status, enrollment_token_id,
			enrolled_at, approved_at) VALUES (?, randomblob(32), 'f', 'h', 'linux', 'amd64', ?, 't', 'x', 'x')`, string(rune('a'+i)), st); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Migrate(ctx, d, all); err != nil {
		t.Fatal(err)
	}
	var ids string
	if err := d.QueryRowContext(ctx, "SELECT group_concat(runner_id, ',' ORDER BY runner_id) FROM network_runner_checks WHERE mode = 'legacy'").Scan(&ids); err != nil || ids != "b,c" {
		t.Fatalf("legacy runners = %q (%v)", ids, err)
	}
	var rev int
	if err := d.QueryRowContext(ctx, "SELECT revision FROM network_state").Scan(&rev); err != nil || rev != 1 {
		t.Fatalf("revision = %d (%v)", rev, err)
	}
}
