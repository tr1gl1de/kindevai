package sqlite

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KIN-176: sessions keep their public id and client details; the list is per user, newest activity first, and a
// session is found by id only for its own user.
func TestSessionRepositoryListAndByID(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	users := NewUserRepository(d)
	for _, id := range []string{"u1", "u2"} {
		insertUser(t, users, domain.User{ID: id, Login: domain.Login(id), PasswordHash: "h", Role: domain.RoleUser, CreatedAt: time.Now()})
	}
	r := NewSessionRepository(d)
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	mk := func(user string, seen time.Time, via domain.SessionVia, ua, addr string) domain.Session {
		t.Helper()
		_, s, err := domain.NewSession(rand.Reader, user, now)
		if err != nil {
			t.Fatal(err)
		}
		s.LastSeenAt, s.Via, s.Client = seen, via, domain.NewSessionClient(ua, addr)
		if err := r.Create(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	older := mk("u1", now.Add(time.Minute), domain.ViaPasskey, "Firefox/133.0", "203.0.113.7")
	newer := mk("u1", now.Add(time.Hour), domain.ViaTelegram, "Telegram-Android/11", "2001:db8:1:2::3")
	foreign := mk("u2", now, domain.ViaPassword, "", "")

	list, err := r.ListByUser(t.Context(), "u1")
	if err != nil || len(list) != 2 || list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Fatalf("ListByUser = %+v, %v", list, err)
	}
	got := list[1]
	if got.Via != domain.ViaPasskey || got.Client.UserAgent != "Firefox/133.0" || got.Client.AddressHint != "203.0.113.0/24" ||
		!got.CreatedAt.Equal(now) || !got.LastSeenAt.Equal(older.LastSeenAt) || string(got.TokenHash) != string(older.TokenHash) {
		t.Fatalf("listed session = %+v", got)
	}
	if s, err := r.ByID(t.Context(), "u1", newer.ID); err != nil || s.Via != domain.ViaTelegram || s.Client.AddressHint != "2001:db8:1::/48" {
		t.Fatalf("ByID = %+v, %v", s, err)
	}
	if _, err := r.ByID(t.Context(), "u1", foreign.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another user's session by id = %v, want ErrNotFound", err)
	}
	if _, err := r.ByID(t.Context(), "u1", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty id = %v, want ErrNotFound", err)
	}
	if s, err := r.ByTokenHash(t.Context(), older.TokenHash); err != nil || s.ID != older.ID || s.Client.UserAgent != "Firefox/133.0" {
		t.Fatalf("ByTokenHash = %+v, %v", s, err)
	}
}

// KIN-176 + KIN-137: deleting a session drops the step-up grants bound to it.
func TestSessionDeleteDropsItsStepUpGrants(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	insertUser(t, NewUserRepository(d), domain.User{ID: "u1", Login: "u1", PasswordHash: "h", Role: domain.RoleUser, CreatedAt: time.Now()})
	r := NewSessionRepository(d)
	_, s, _ := domain.NewSession(rand.Reader, "u1", time.Now())
	if err := r.Create(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(t.Context(), `INSERT INTO step_up_grants(id, session_hash, user_id, scope, method, created_at, expires_at)
		VALUES ('g1', ?, 'u1', 'sessions:revoke', 'password', 'a', 'b')`, s.TokenHash); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete(t.Context(), s.TokenHash); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM step_up_grants").Scan(&n); err != nil || n != 0 {
		t.Fatalf("grants left = %d (%v)", n, err)
	}
}
