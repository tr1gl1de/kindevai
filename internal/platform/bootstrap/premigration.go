package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Pre-migration backups (KIN-230). Migrations are forward-only and run at startup, so before a new binary applies
// pending migrations to an existing database it writes a consistent copy of it (VACUUM INTO) to BackupDir. A failed
// backup stops the start: nothing is migrated without one. Only the newest PreMigrationBackups copies are kept;
// files of any other name in the directory are never touched. Restoring: stop the Control Plane, copy the backup
// over DBPath (removing platform.db-wal and platform.db-shm), start the release that matches its schema version.
// The copy holds secrets encrypted with the installation key, which it does not contain.

// DefaultPreMigrationBackups is how many pre-migration backups are kept by default.
const DefaultPreMigrationBackups = 3

const backupPrefix = "pre-migration-"

// BackupDir is where the pre-migration backups of a data directory go.
func BackupDir(dataDir string) string { return filepath.Join(dataDir, "backups") }

// preMigrationBackup backs the database up when migrations are pending on an existing schema and returns the
// backup's path ("" when none was needed or backups are disabled). Failing to remove older backups does not stop the
// start (the new backup exists): it is returned as warn.
func preMigrationBackup(ctx context.Context, d *sql.DB, migrations fs.FS, dataDir string, keep int,
	now time.Time) (path string, warn, err error) {
	if keep < 0 {
		return "", nil, nil
	}
	if keep == 0 {
		keep = DefaultPreMigrationBackups
	}
	from, err := db.Version(ctx, d)
	if err != nil {
		return "", nil, err
	}
	pending, cerr := db.Check(ctx, d, migrations)
	if cerr != nil || pending == 0 || from == 0 { // a fresh database has nothing to lose; errors surface in Migrate
		return "", nil, nil
	}
	dir := BackupDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("pre-migration backup: %w", err)
	}
	name := fmt.Sprintf("%s%s-v%04d-to-v%04d.db", backupPrefix, now.UTC().Format("20060102T150405Z"), from, from+pending)
	path = filepath.Join(dir, name)
	if _, err := os.Lstat(path); err == nil {
		return "", nil, fmt.Errorf("pre-migration backup: %s already exists", path)
	}
	if _, err := d.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		_ = os.Remove(path)
		return "", nil, fmt.Errorf("pre-migration backup to %s: %w", path, err)
	}
	if err := errors.Join(os.Chmod(path, 0o600), syncFile(path)); err != nil {
		_ = os.Remove(path) // an incomplete copy must not count as one
		return "", nil, fmt.Errorf("pre-migration backup to %s: %w", path, err)
	}
	if err := prune(dir, keep, os.Remove); err != nil {
		warn = fmt.Errorf("removing older pre-migration backups: %w", err)
	}
	return path, warn, nil
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// prune removes all but the newest keep pre-migration backups (their names sort by time).
func prune(dir string, keep int, remove func(string) error) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range es {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), backupPrefix) && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for len(names) > keep {
		if err := remove(filepath.Join(dir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}
