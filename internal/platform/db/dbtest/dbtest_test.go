package dbtest_test

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

func TestOpenIsFullyMigrated(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	all, err := fs.Glob(db.Migrations(), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := db.Version(t.Context(), d); err != nil || v != len(all) {
		t.Fatalf("version = %d, %v; want %d", v, err, len(all))
	}
	if n, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil || n != 0 {
		t.Fatalf("migrate on a copy = %d, %v; want a no-op", n, err)
	}
	var mode string
	if err := d.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	var fk int
	if err := d.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
}

func TestCopiesAreIndependent(t *testing.T) {
	t.Parallel()
	a, b := dbtest.Open(t), dbtest.Open(t)
	if _, err := a.ExecContext(t.Context(), "CREATE TABLE only_in_a(x)"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.QueryRowContext(t.Context(),
		"SELECT count(*) FROM sqlite_master WHERE name = 'only_in_a'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("second copy sees the first one's table: %d, %v", n, err)
	}
}

func TestPathIsAFreshFileInTheTestTempDir(t *testing.T) {
	t.Parallel()
	p1, p2 := dbtest.Path(t), dbtest.Path(t)
	if p1 == p2 || filepath.Base(p1) != "test.db" {
		t.Fatalf("paths = %q, %q", p1, p2)
	}
	d, err := db.Open(t.Context(), p1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if n, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil || n != 0 {
		t.Fatalf("migrate = %d, %v; want a no-op", n, err)
	}
}

// KIN-253: the counted database runs statements as the plain one and counts each of them, in transactions too.
func TestOpenCountedCountsStatements(t *testing.T) {
	t.Parallel()
	d, c := dbtest.OpenCounted(t)
	ctx := t.Context()
	n := c.Count(func() {
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "CREATE TABLE x(a INTEGER)"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO x(a) VALUES (?)", 7); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		var a int
		if err := d.QueryRowContext(ctx, "SELECT a FROM x WHERE a = ?", 7).Scan(&a); err != nil || a != 7 {
			t.Fatalf("a = %d, %v", a, err)
		}
	})
	if n != 3 {
		t.Fatalf("counted %d statements, want 3", n)
	}
	if n := c.Count(func() {}); n != 0 {
		t.Fatalf("counted %d statements of nothing", n)
	}
}
