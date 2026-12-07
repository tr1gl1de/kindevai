package db

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// KIN-176: sessions that exist when the session_details migration runs get distinct random public ids and empty
// client details; ids stay unique. Found by name so the test survives a renumbering.
func TestSessionDetailsMigrationGivesExistingSessionsIDs(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	all := Migrations()
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, n := range names {
		if strings.Contains(n, "_session_details") {
			target = n
		}
	}
	if target == "" {
		t.Fatal("session_details migration not found")
	}
	before := fstest.MapFS{}
	for _, n := range names {
		if n < target {
			b, err := fs.ReadFile(all, n)
			if err != nil {
				t.Fatal(err)
			}
			before[n] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := Migrate(ctx, d, before); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'alice', 'h', 'user', 'x')",
		"INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at) VALUES (x'01', 'u1', 'a', 'b', 'c')",
		"INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at) VALUES (x'02', 'u1', 'a', 'b', 'c')",
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := Migrate(ctx, d, all); err != nil {
		t.Fatal(err)
	}
	var n, distinct int
	if err := d.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT id) FROM user_sessions
		WHERE length(id) = 32 AND user_agent = '' AND address_hint = ''`).Scan(&n, &distinct); err != nil || n != 2 || distinct != 2 {
		t.Fatalf("sessions with ids = %d distinct %d (%v)", n, distinct, err)
	}
	if _, err := d.ExecContext(ctx, "UPDATE user_sessions SET id = (SELECT id FROM user_sessions WHERE token_hash = x'01') WHERE token_hash = x'02'"); err == nil {
		t.Fatal("duplicate session ids accepted")
	}
}
