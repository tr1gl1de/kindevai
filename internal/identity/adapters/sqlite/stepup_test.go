package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func stepUpFixture(t *testing.T) (*StepUpRepository, *SessionRepository, []byte, time.Time) {
	t.Helper()
	d := testDB(t)
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	insertUser(t, NewUserRepository(d), domain.User{ID: "u1", Login: "owner", PasswordHash: "h", Role: domain.RoleOwner, CreatedAt: now})
	sessions := NewSessionRepository(d)
	hash := domain.HashSessionToken("token")
	if err := sessions.Create(t.Context(), domain.Session{TokenHash: hash, UserID: "u1", CreatedAt: now, LastSeenAt: now, Via: domain.ViaPassword}); err != nil {
		t.Fatal(err)
	}
	return NewStepUpRepository(d), sessions, hash, now
}

func TestStepUpGrantConsumeOnce(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	ctx := t.Context()
	if err := r.CreateGrant(ctx, domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpPassword, now)); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeGrant(ctx, hash, "terminal:r2", now); err != nil || ok {
		t.Fatalf("wrong scope consumed: %v %v", ok, err)
	}
	if ok, err := r.ConsumeGrant(ctx, domain.HashSessionToken("other"), "terminal:r1", now); err != nil || ok {
		t.Fatalf("other session consumed: %v %v", ok, err)
	}
	if ok, err := r.ConsumeGrant(ctx, hash, "terminal:r1", now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("consume = %v %v, want true", ok, err)
	}
	if ok, err := r.ConsumeGrant(ctx, hash, "terminal:r1", now.Add(time.Minute)); err != nil || ok {
		t.Fatalf("replay consumed: %v %v", ok, err)
	}
}

func TestStepUpGrantExpired(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	if err := r.CreateGrant(t.Context(), domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpPassword, now)); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeGrant(t.Context(), hash, "terminal:r1", now.Add(domain.StepUpGrantTTL)); err != nil || ok {
		t.Fatalf("expired grant consumed: %v %v", ok, err)
	}
}

func TestStepUpSessionRevokeKillsGrantsAndChallenges(t *testing.T) {
	t.Parallel()
	r, sessions, hash, now := stepUpFixture(t)
	ctx := t.Context()
	if err := r.CreateGrant(ctx, domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpPassword, now)); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateChallenge(ctx, domain.NewStepUpChallenge("c1", hash, "u1", "terminal:r1", 42, now)); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeGrant(ctx, hash, "terminal:r1", now); err != nil || ok {
		t.Fatalf("grant survived logout: %v %v", ok, err)
	}
	if _, err := r.Challenge(ctx, "c1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("challenge survived logout: %v", err)
	}
}

func TestStepUpChallengeLifecycle(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	ctx := t.Context()
	c := domain.NewStepUpChallenge("c1", hash, "u1", "terminal:r1", 42, now)
	if err := r.CreateChallenge(ctx, c); err != nil {
		t.Fatal(err)
	}
	if p, err := r.HasPendingChallenges(ctx, now); err != nil || !p {
		t.Fatalf("pending = %v %v", p, err)
	}
	if p, err := r.HasPendingChallenges(ctx, now.Add(domain.StepUpChallengeTTL)); err != nil || p {
		t.Fatalf("expired challenge still pending: %v %v", p, err)
	}
	got, err := r.Challenge(ctx, "c1")
	if err != nil || got.TelegramID != 42 || got.Scope != "terminal:r1" || string(got.SessionHash) != string(hash) ||
		got.State(now) != domain.ChallengePending || !got.ExpiresAt.Equal(c.ExpiresAt) {
		t.Fatalf("Challenge = %+v, %v", got, err)
	}
	if err := got.Decide(42, true, now); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveDecision(ctx, got); err != nil {
		t.Fatal(err)
	}
	// A concurrent second decision of the same challenge is refused by the store as well.
	if err := r.SaveDecision(ctx, got); !errors.Is(err, domain.ErrStepUpChallengeClosed) {
		t.Fatalf("second decision = %v, want ErrStepUpChallengeClosed", err)
	}
	if got, _ := r.Challenge(ctx, "c1"); got.State(now) != domain.ChallengeGranted || got.DecidedAt == nil {
		t.Fatalf("decided challenge = %+v", got)
	}
	if p, _ := r.HasPendingChallenges(ctx, now); p {
		t.Fatal("decided challenge still pending")
	}
}

func TestStepUpDeleteBefore(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	ctx := t.Context()
	_ = r.CreateGrant(ctx, domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpPassword, now))
	_ = r.CreateChallenge(ctx, domain.NewStepUpChallenge("c1", hash, "u1", "terminal:r1", 42, now))
	if err := r.DeleteBefore(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Challenge(ctx, "c1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("old challenge kept: %v", err)
	}
	if ok, _ := r.ConsumeGrant(ctx, hash, "terminal:r1", now); ok {
		t.Fatal("old grant kept")
	}
}

// KIN-196: Owner recovery revokes every grant and challenge of the user, whatever their session; others' stay.
func TestStepUpRevokeByUser(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	ctx := t.Context()
	insertUser(t, NewUserRepository(r.db), domain.User{ID: "u2", Login: "alice", PasswordHash: "h", Role: domain.RoleUser, CreatedAt: now})
	other := domain.HashSessionToken("alice")
	if err := NewSessionRepository(r.db).Create(ctx, domain.Session{TokenHash: other, UserID: "u2", CreatedAt: now, LastSeenAt: now,
		Via: domain.ViaPassword}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []domain.StepUpGrant{domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpTelegram, now),
		domain.NewStepUpGrant("g2", other, "u2", "terminal:r1", domain.StepUpPassword, now)} {
		if err := r.CreateGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.CreateChallenge(ctx, domain.NewStepUpChallenge("c1", hash, "u1", "terminal:r1", 42, now)); err != nil {
		t.Fatal(err)
	}
	if err := r.RevokeByUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeGrant(ctx, hash, "terminal:r1", now); err != nil || ok {
		t.Fatalf("revoked grant consumed: %v %v", ok, err)
	}
	if _, err := r.Challenge(ctx, "c1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("challenge survived revocation: %v", err)
	}
	if ok, err := r.ConsumeGrant(ctx, other, "terminal:r1", now); err != nil || !ok {
		t.Fatalf("another user's grant = %v %v, want kept", ok, err)
	}
}
