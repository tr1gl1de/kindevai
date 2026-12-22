package db

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

// KIN-528: the cause column is added to existing refused merges as "" (not known), their text kept.
func TestMigrationMergeCauseKeepsRefusedMerges(t *testing.T) {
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
		if n < "0117" {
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
	c, err := d.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, q := range []string{
		"PRAGMA foreign_keys = OFF",
		`INSERT INTO change_set_artifacts(execution_id, repository, branch, task_id, step_id, head_sha, state, merge_state,
		 merge_error, created_at, updated_at) VALUES ('e1', 'a/b', 'feature/x', 't1', 's1', 'h', 'open', 'failed', 'refused', 'x', 'x')`,
		"PRAGMA foreign_keys = ON",
	} {
		if _, err := c.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = c.Close()
	if _, err := Migrate(ctx, d, all); err != nil {
		t.Fatal(err)
	}
	var cause, why string
	if err := d.QueryRowContext(ctx, "SELECT merge_cause, merge_error FROM change_set_artifacts").Scan(&cause, &why); err != nil ||
		cause != "" || why != "refused" {
		t.Fatalf("cause %q error %q: %v", cause, why, err)
	}
}
