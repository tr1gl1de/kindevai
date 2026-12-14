// Package dbtest gives tests a fresh, fully migrated SQLite database per test without paying for the migrations
// each time (KIN-175): the schema is migrated once per test binary into an in-memory template, and every test
// gets its own copy of it as a file in t.TempDir(). Tests never share a database file. Import it only from tests.
package dbtest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

var template = sync.OnceValues(build)

// build migrates a scratch database once and returns its bytes as one self-contained file (VACUUM INTO folds the
// WAL in). The scratch directory is removed before returning, so nothing outside a test's TempDir outlives it.
func build() ([]byte, error) {
	dir, err := os.MkdirTemp("", "kindev-dbtest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck // best effort: a leftover scratch dir is harmless
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(dir, "migrate.db"))
	if err != nil {
		return nil, err
	}
	defer d.Close() //nolint:errcheck // read-only from here on
	if _, err := db.Migrate(ctx, d, db.Migrations()); err != nil {
		return nil, fmt.Errorf("migrating the template database: %w", err)
	}
	out := filepath.Join(dir, "template.db")
	if _, err := d.ExecContext(ctx, "VACUUM INTO ?", out); err != nil {
		return nil, fmt.Errorf("writing the template database: %w", err)
	}
	return os.ReadFile(out)
}

// WriteFile writes a fully migrated database to path (which must not exist yet; missing parent directories are
// created owner-only), e.g. a data directory's database file before a server under test bootstraps over it.
// Opening it with db.Open and running db.Migrate is a no-op.
func WriteFile(t testing.TB, path string) {
	t.Helper()
	b, err := template()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// Path returns a fresh, fully migrated database file in t.TempDir().
func Path(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	WriteFile(t, path)
	return path
}

// OpenPath writes a fully migrated database to path and opens it with db.Open; it is closed on cleanup.
func OpenPath(t testing.TB, path string) *sql.DB {
	t.Helper()
	WriteFile(t, path)
	d, err := db.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// Open returns a fresh, fully migrated database in t.TempDir(), opened with db.Open and closed on cleanup.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	return OpenPath(t, filepath.Join(t.TempDir(), "test.db"))
}
