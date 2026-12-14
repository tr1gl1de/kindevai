package db

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// KIN-148: the telegram_web_login migration rebuilds user_sessions to allow via 'telegram_web' (and 'passkey');
// existing sessions survive, still cascade with their user, and an unknown via is still refused. The migration is
// found by name so the test keeps working when its number changes.
func TestTelegramWebLoginMigrationKeepsSessions(t *testing.T) {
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
		if strings.Contains(n, "_telegram_web_login") {
			target = n
		}
	}
	if target == "" {
		t.Fatal("telegram_web_login migration not found")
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
		"INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at, via) VALUES (x'01', 'u1', 'a', 'b', 'c', 'telegram')",
		"INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at) VALUES (x'02', 'u1', 'a', 'b', 'c')",
		// KIN-137 step-up grants reference user_sessions: they must survive the rebuild and still cascade.
		"INSERT INTO step_up_grants(id, session_hash, user_id, scope, method, created_at, expires_at) VALUES ('g1', x'01', 'u1', 's', 'password', 'a', 'b')",
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := Migrate(ctx, d, all); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM user_sessions WHERE (token_hash = x'01' AND via = 'telegram' AND expires_at = 'c') OR (token_hash = x'02' AND via = 'password')").Scan(&n); err != nil || n != 2 {
		t.Fatalf("kept sessions = %d (%v)", n, err)
	}
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM step_up_grants").Scan(&n); err != nil || n != 1 {
		t.Fatalf("step-up grants after the rebuild = %d (%v)", n, err)
	}
	for _, via := range []string{"telegram_web", "passkey"} {
		if _, err := d.ExecContext(ctx, "INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at, via) VALUES (?, 'u1', 'a', 'b', 'c', ?)", []byte(via), via); err != nil {
			t.Fatalf("via %s: %v", via, err)
		}
	}
	if _, err := d.ExecContext(ctx, "INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at, via) VALUES (x'09', 'u1', 'a', 'b', 'c', 'bogus')"); err == nil {
		t.Fatal("unknown via accepted")
	}
	if _, err := d.ExecContext(ctx, "DELETE FROM users WHERE id = 'u1'"); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM user_sessions").Scan(&n); err != nil || n != 0 {
		t.Fatalf("sessions after user delete = %d (%v)", n, err)
	}
	if _, err := d.ExecContext(ctx, "INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u2', 'bob', 'h', 'user', 'x')"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO user_sessions(token_hash, user_id, created_at, last_seen_at, expires_at) VALUES (x'03', 'u2', 'a', 'b', 'c')",
		"INSERT INTO step_up_grants(id, session_hash, user_id, scope, method, created_at, expires_at) VALUES ('g2', x'03', 'u2', 's', 'password', 'a', 'b')",
		"DELETE FROM user_sessions WHERE token_hash = x'03'",
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM step_up_grants WHERE id = 'g2'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("grant of a deleted session = %d (%v), want cascade", n, err)
	}
}
