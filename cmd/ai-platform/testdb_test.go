package main

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

// seedDB gives a data directory that has no database yet the migrated schema from the test binary's template
// (KIN-175: migrating from scratch dominated this package's run time). The schema has no key check, so bootstrap
// still treats the installation as fresh — exactly like a first run interrupted after its migrations.
func seedDB(t testing.TB, dataDir string) {
	t.Helper()
	path := bootstrap.DBPath(dataDir)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		dbtest.WriteFile(t, path)
	} else if err != nil {
		t.Fatal(err)
	}
}

// newDataDir is a fresh data directory in t.TempDir() with a migrated, not yet established database.
func newDataDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	seedDB(t, dir)
	return dir
}
