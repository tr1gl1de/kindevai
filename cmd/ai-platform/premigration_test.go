package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPreMigrationBackupsFlag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"3", 3, false}, {"1", 1, false}, {"100", 100, false},
		{"0", -1, false}, // 0 disables the backups (bootstrap: negative)
		{"-1", 0, true}, {"101", 0, true}, {"x", 0, true}, {"", 0, true},
	} {
		got, err := preMigrationBackups(tc.in)
		if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
			t.Errorf("preMigrationBackups(%q) = %d, %v; want %d (error %v)", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestServeRejectsAnInvalidPreMigrationBackupsFlag(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	err := serve(t.Context(), []string{"--data-dir", t.TempDir(), "--pre-migration-backups", "many"}, &stderr, nil)
	if err == nil || !strings.Contains(err.Error(), "--pre-migration-backups") {
		t.Fatalf("serve = %v, want a --pre-migration-backups error", err)
	}
}
