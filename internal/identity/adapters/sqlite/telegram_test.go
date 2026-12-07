package sqlite

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

func TestTelegramIdentityUniqueness(t *testing.T) {
	t.Parallel()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	users := NewUserRepository(d)
	for _, id := range []string{"u1", "u2"} {
		if err := users.Create(t.Context(), domain.User{ID: id, Login: domain.Login(id + "x"), PasswordHash: "h", Role: domain.RoleUser, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	r := NewTelegramRepository(d)
	now := time.Now()
	if err := r.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u1", TelegramID: 42, LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u2", TelegramID: 42, LinkedAt: now}); !errors.Is(err, domain.ErrTelegramTaken) {
		t.Fatalf("same Telegram ID: %v, want ErrTelegramTaken", err)
	}
	if err := r.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u1", TelegramID: 43, LinkedAt: now}); !errors.Is(err, domain.ErrUserHasTelegram) {
		t.Fatalf("same user: %v, want ErrUserHasTelegram", err)
	}
	if err := r.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "nobody", TelegramID: 44, LinkedAt: now}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user: %v, want ErrNotFound", err)
	}
}

func TestOldLinkRequestsArePurged(t *testing.T) {
	t.Parallel()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := NewUserRepository(d).Create(t.Context(), domain.User{ID: "u1", Login: "alice", PasswordHash: "h", Role: domain.RoleUser, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r := NewTelegramRepository(d)
	now := time.Now()
	for i, created := range []time.Time{now.Add(-48 * time.Hour), now} {
		req := domain.LinkRequest{ID: string(rune('a' + i)), TokenHash: domain.HashLinkToken(string(rune('a' + i))), UserID: "u1",
			SessionHash: []byte("s"), CreatedAt: created, ExpiresAt: created.Add(domain.LinkRequestTTL)}
		if err := r.CreateLinkRequest(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.DeleteLinkRequestsBefore(t.Context(), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if l, err := r.LatestLinkRequest(t.Context(), "u1"); err != nil || l.ID != "b" {
		t.Fatalf("latest = %+v, %v", l, err)
	}
	var n int
	_ = d.QueryRowContext(t.Context(), "SELECT count(*) FROM telegram_link_requests").Scan(&n)
	if n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestWebLoginIsSingleUseAndSessionsStoreTelegramWeb(t *testing.T) {
	t.Parallel()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	r := NewTelegramRepository(d)
	now := time.Now()
	if err := r.UseWebLogin(t.Context(), []byte("digest-1"), now.Add(10*time.Minute), now); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := r.UseWebLogin(t.Context(), []byte("digest-1"), now.Add(10*time.Minute), now); !errors.Is(err, domain.ErrWebLoginReplayed) {
		t.Fatalf("second use: %v, want ErrWebLoginReplayed", err)
	}
	// An expired mark is purged by the next use; the result itself is refused by auth_date by then.
	if err := r.UseWebLogin(t.Context(), []byte("digest-2"), now.Add(10*time.Minute), now.Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM telegram_web_logins").Scan(&n); err != nil || n != 1 {
		t.Fatalf("marks after purge = %d (%v), want 1", n, err)
	}

	if err := NewUserRepository(d).Create(t.Context(), domain.User{ID: "u1", Login: "alice", Role: domain.RoleUser, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	sessions := NewSessionRepository(d)
	_, s, err := domain.NewSession(strings.NewReader(strings.Repeat("k", 32)), "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	s.Via = domain.ViaTelegramWeb
	if err := sessions.Create(t.Context(), s); err != nil {
		t.Fatalf("telegram_web session: %v", err)
	}
	got, err := sessions.ByTokenHash(t.Context(), s.TokenHash)
	if err != nil || got.Via != domain.ViaTelegramWeb {
		t.Fatalf("session via = %q (%v)", got.Via, err)
	}
	if err := sessions.DeleteByUserVia(t.Context(), "u1", domain.ViaTelegramWeb); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.ByTokenHash(t.Context(), s.TokenHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after revoke: %v", err)
	}
}
