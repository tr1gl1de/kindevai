package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// firstMigrations is the binary's schema without its last n migrations: an older release's database.
func firstMigrations(t *testing.T, drop int) fs.FS {
	t.Helper()
	all := db.Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, n := range names[:len(names)-drop] {
		b, err := fs.ReadFile(all, n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = &fstest.MapFile{Data: b}
	}
	return out
}

func migrationCount(t *testing.T) int {
	t.Helper()
	names, err := fs.Glob(db.Migrations(), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

func runWith(t *testing.T, opts Options) (*Installation, error) {
	t.Helper()
	inst, err := Run(t.Context(), opts)
	if err == nil {
		t.Cleanup(func() { _ = inst.Close() })
	}
	return inst, err
}

func backups(t *testing.T, dataDir string) []string {
	t.Helper()
	es, err := os.ReadDir(BackupDir(dataDir))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// olderInstallation creates a data dir whose database lacks the binary's last drop migrations, then closes it.
func olderInstallation(t *testing.T, drop int) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	inst, err := Run(t.Context(), Options{DataDir: dir, Migrations: firstMigrations(t, drop)})
	if err != nil {
		t.Fatalf("older Run: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPreMigrationBackupIsTakenOnlyWhenMigrationsArePending(t *testing.T) {
	t.Parallel()
	n := migrationCount(t)
	dir := olderInstallation(t, 2)
	if got := backups(t, dir); len(got) != 0 {
		t.Fatalf("a fresh install wrote backups: %v", got)
	}
	inst, err := runWith(t, Options{DataDir: dir, Now: func() time.Time { return time.Date(2026, 12, 11, 17, 4, 5, 0, time.UTC) }})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := backups(t, dir)
	want := "pre-migration-20261211T170405Z-v" + pad(n-2) + "-to-v" + pad(n) + ".db"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("backups = %v, want [%s]", got, want)
	}
	if inst.PreMigrationBackup != filepath.Join(BackupDir(dir), want) {
		t.Fatalf("PreMigrationBackup = %q", inst.PreMigrationBackup)
	}
	fi, err := os.Stat(inst.PreMigrationBackup)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, want 0600", fi.Mode().Perm())
	}
	// The backup is a consistent database at the old schema version.
	bdb, err := sql.Open("sqlite", "file:"+inst.PreMigrationBackup+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer bdb.Close()
	if v, err := db.Version(context.Background(), bdb); err != nil || v != n-2 {
		t.Fatalf("backup schema version = %d, %v; want %d", v, err, n-2)
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	// A restart with a current schema takes no backup.
	if _, err := runWith(t, Options{DataDir: dir}); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if got := backups(t, dir); len(got) != 1 {
		t.Fatalf("restart wrote another backup: %v", got)
	}
}

func pad(v int) string { return fmt.Sprintf("%04d", v) }

func TestPreMigrationBackupsKeepTheNewestN(t *testing.T) {
	t.Parallel()
	dir := olderInstallation(t, 4)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for drop := 3; drop >= 0; drop-- {
		at = at.Add(time.Hour)
		now := at
		inst, err := Run(t.Context(), Options{DataDir: dir, Migrations: firstMigrations(t, drop), PreMigrationBackups: 2,
			Now: func() time.Time { return now }})
		if err != nil {
			t.Fatalf("Run (drop %d): %v", drop, err)
		}
		if err := inst.Close(); err != nil {
			t.Fatal(err)
		}
	}
	got := backups(t, dir)
	if len(got) != 2 || !strings.Contains(got[0], "T030000Z") || !strings.Contains(got[1], "T040000Z") {
		t.Fatalf("backups = %v, want the two newest", got)
	}
}

func TestPreMigrationBackupLeavesOtherFilesAlone(t *testing.T) {
	t.Parallel()
	dir := olderInstallation(t, 1)
	if err := os.MkdirAll(BackupDir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(BackupDir(dir), "my-manual-copy.db")
	if err := os.WriteFile(mine, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runWith(t, Options{DataDir: dir, PreMigrationBackups: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatalf("an operator's file was removed: %v", err)
	}
}

func TestFailedPreMigrationBackupStopsTheMigration(t *testing.T) {
	t.Parallel()
	n := migrationCount(t)
	dir := olderInstallation(t, 1)
	if err := os.WriteFile(BackupDir(dir), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runWith(t, Options{DataDir: dir})
	if err == nil || !strings.Contains(err.Error(), "pre-migration backup") {
		t.Fatalf("Run = %v, want a pre-migration backup error", err)
	}
	d, err := db.Open(t.Context(), DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if v, err := db.Version(t.Context(), d); err != nil || v != n-1 {
		t.Fatalf("schema version after the failed backup = %d, %v; want %d (not migrated)", v, err, n-1)
	}
}

func TestPreMigrationBackupCanBeDisabled(t *testing.T) {
	t.Parallel()
	dir := olderInstallation(t, 1)
	inst, err := runWith(t, Options{DataDir: dir, PreMigrationBackups: -1})
	if err != nil {
		t.Fatal(err)
	}
	if got := backups(t, dir); len(got) != 0 || inst.PreMigrationBackup != "" {
		t.Fatalf("backups = %v (%q), want none", got, inst.PreMigrationBackup)
	}
}

func TestPruneReportsAnUndeletableBackupWithoutStopping(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, n := range []string{"pre-migration-20260101T000000Z-v0001-to-v0002.db", "pre-migration-20260102T000000Z-v0002-to-v0003.db"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := prune(dir, 1, func(string) error { return os.ErrPermission })
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("prune = %v, want the removal error", err)
	}
}
