package app

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func (f *fakeSessions) ByID(_ context.Context, userID, id string) (domain.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.byHash {
		if s.ID == id && s.UserID == userID {
			return s, nil
		}
	}
	return domain.Session{}, domain.ErrNotFound
}

func (f *fakeSessions) ListByUser(_ context.Context, userID string) ([]domain.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Session
	for _, s := range f.byHash {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b domain.Session) int { return b.LastSeenAt.Compare(a.LastSeenAt) })
	return out, nil
}

type sessionsFixture struct {
	svc      *SessionsService
	sessions *fakeSessions
	audit    *memAudit
	stepUp   *memStepUp
	clock    *clock
}

func newSessionsFixture() *sessionsFixture {
	f := &sessionsFixture{
		sessions: &fakeSessions{byHash: map[string]domain.Session{}},
		audit:    &memAudit{},
		stepUp:   &memStepUp{granted: map[string]int{}},
		clock:    &clock{time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)},
	}
	users := &fakeUsers{byLogin: map[domain.Login]domain.User{
		"alice": {ID: "u1", Login: "alice", Role: domain.RoleUser},
		"bob":   {ID: "u2", Login: "bob", Role: domain.RoleUser},
	}}
	f.svc = &SessionsService{Sessions: f.sessions, Users: users, StepUp: f.stepUp, Tx: directTx{}, Audit: f.audit, Now: f.clock.Now}
	return f
}

// add stores a session of userID opened via v, last seen ago before now.
func (f *sessionsFixture) add(t *testing.T, userID string, v domain.SessionVia, ago time.Duration) domain.Session {
	t.Helper()
	_, s, err := domain.NewSession(rand.Reader, userID, f.clock.Now().Add(-ago-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	s.Via, s.LastSeenAt = v, f.clock.Now().Add(-ago)
	s.Client = domain.NewSessionClient("Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "203.0.113.9")
	_ = f.sessions.Create(t.Context(), s)
	return s
}

func TestSessionsListMarksCurrentAndSkipsExpiredAndForeign(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	cur := f.add(t, "u1", domain.ViaPasskey, 0)
	other := f.add(t, "u1", domain.ViaTelegram, time.Hour)
	f.add(t, "u1", domain.ViaPassword, domain.SessionIdleTTL+time.Minute) // expired, not yet purged
	f.add(t, "u2", domain.ViaPassword, 0)

	list, err := f.svc.List(t.Context(), "u1", cur.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != cur.ID || !list[0].Current || list[1].ID != other.ID || list[1].Current {
		t.Fatalf("list = %+v", list)
	}
	if list[1].Via != domain.ViaTelegram || list[1].Client.Browser() != "Firefox" || list[1].Client.AddressHint != "203.0.113.0/24" {
		t.Fatalf("details = %+v", list[1])
	}
}

func TestSessionsRevokeOne(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	cur := f.add(t, "u1", domain.ViaPassword, 0)
	other := f.add(t, "u1", domain.ViaPasskey, time.Hour)
	foreign := f.add(t, "u2", domain.ViaPassword, 0)

	if err := f.svc.Revoke(t.Context(), "u1", cur.TokenHash, cur.ID); !errors.Is(err, domain.ErrCurrentSession) {
		t.Fatalf("revoke current = %v, want ErrCurrentSession", err)
	}
	if err := f.svc.Revoke(t.Context(), "u1", cur.TokenHash, foreign.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoke another user's session = %v, want ErrNotFound", err)
	}
	if err := f.svc.Revoke(t.Context(), "u1", cur.TokenHash, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoke unknown = %v", err)
	}
	if err := f.svc.Revoke(t.Context(), "u1", cur.TokenHash, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.ByTokenHash(t.Context(), other.TokenHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("revoked session still exists")
	}
	for _, s := range []domain.Session{cur, foreign} {
		if _, err := f.sessions.ByTokenHash(t.Context(), s.TokenHash); err != nil {
			t.Fatalf("session %s was removed too", s.ID)
		}
	}
	if len(f.audit.entries) != 1 {
		t.Fatalf("audit = %+v", f.audit.entries)
	}
	e := f.audit.entries[0]
	if e.Kind != KindSessionRevoked || e.Subject != "user:u1" || e.Details["sessionRef"] != other.ID || e.Details["via"] != "passkey" ||
		e.Details["browser"] != "Firefox" || e.Details["os"] != "Linux" {
		t.Fatalf("audit entry = %+v", e)
	}
	for _, v := range e.Details {
		if strings.Contains(v, string(other.TokenHash)) {
			t.Fatal("audit carries the token hash")
		}
	}
}

func TestSessionsRevokeOthersKeepsCurrent(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	cur := f.add(t, "u1", domain.ViaPassword, 0)
	f.add(t, "u1", domain.ViaPasskey, time.Hour)
	f.add(t, "u1", domain.ViaTelegramWeb, 2*time.Hour)
	foreign := f.add(t, "u2", domain.ViaPassword, 0)

	n, err := f.svc.RevokeOthers(t.Context(), "u1", cur.TokenHash)
	if err != nil || n != 2 {
		t.Fatalf("RevokeOthers = %d, %v", n, err)
	}
	left, _ := f.sessions.ListByUser(t.Context(), "u1")
	if len(left) != 1 || left[0].ID != cur.ID {
		t.Fatalf("left = %+v", left)
	}
	if _, err := f.sessions.ByTokenHash(t.Context(), foreign.TokenHash); err != nil {
		t.Fatal("another user's session was revoked")
	}
	if k := f.audit.kinds(); len(k) != 2 || k[0] != KindSessionRevoked || k[1] != KindSessionRevoked {
		t.Fatalf("audit = %v", k)
	}
	if n, err := f.svc.RevokeOthers(t.Context(), "u1", cur.TokenHash); err != nil || n != 0 {
		t.Fatalf("second RevokeOthers = %d, %v", n, err)
	}
}

// From the Telegram Mini App (a phone that may be borrowed or left open), ending other sessions needs a fresh
// step-up grant for sessions:revoke, used up only when something is ended (KIN-177 rule).
func TestSessionsRevokeFromMiniAppNeedsStepUp(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	mini := f.add(t, "u1", domain.ViaTelegram, 0)
	web := f.add(t, "u1", domain.ViaPasskey, time.Hour)
	web2 := f.add(t, "u1", domain.ViaPassword, time.Hour)

	if err := f.svc.Revoke(t.Context(), "u1", mini.TokenHash, web.ID); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("revoke from Mini App without grant = %v", err)
	}
	if _, err := f.svc.RevokeOthers(t.Context(), "u1", mini.TokenHash); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("revoke others from Mini App without grant = %v", err)
	}
	f.stepUp.granted["terminal:r1"] = 1
	if err := f.svc.Revoke(t.Context(), "u1", mini.TokenHash, web.ID); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("a grant for another scope counted: %v", err)
	}
	f.stepUp.granted[ScopeSessionsRevoke] = 1
	// Refusals that end nothing keep the grant.
	if err := f.svc.Revoke(t.Context(), "u1", mini.TokenHash, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}
	if err := f.svc.Revoke(t.Context(), "u1", mini.TokenHash, web.ID); err != nil {
		t.Fatalf("revoke with grant = %v", err)
	}
	if f.stepUp.granted[ScopeSessionsRevoke] != 0 {
		t.Fatal("grant not used up")
	}
	if _, err := f.svc.RevokeOthers(t.Context(), "u1", mini.TokenHash); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("used grant counted again: %v", err)
	}
	f.stepUp.granted[ScopeSessionsRevoke] = 1
	if n, err := f.svc.RevokeOthers(t.Context(), "u1", mini.TokenHash); err != nil || n != 1 {
		t.Fatalf("revoke others with grant = %d, %v", n, err)
	}
	if _, err := f.sessions.ByTokenHash(t.Context(), web2.TokenHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("other session survived")
	}
	// Nothing left to end: no step-up asked.
	if n, err := f.svc.RevokeOthers(t.Context(), "u1", mini.TokenHash); err != nil || n != 0 {
		t.Fatalf("nothing to revoke = %d, %v", n, err)
	}
}

func TestSessionsWithoutStepUpServiceFailClosedForMiniApp(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	f.svc.StepUp = nil
	mini := f.add(t, "u1", domain.ViaTelegram, 0)
	web := f.add(t, "u1", domain.ViaPassword, time.Hour)
	if err := f.svc.Revoke(t.Context(), "u1", mini.TokenHash, web.ID); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("revoke = %v", err)
	}
	// A website session needs no step-up even without the service.
	if err := f.svc.Revoke(t.Context(), "u1", web.TokenHash, mini.ID); err != nil {
		t.Fatalf("website revoke = %v", err)
	}
}

// The sign-in paths remember the client the HTTP layer put in the context.
func TestLoginRemembersSessionClient(t *testing.T) {
	t.Parallel()
	f := newAuthFixture()
	ctx := WithSessionClient(t.Context(), domain.NewSessionClient("Firefox/133.0", "198.51.100.20"))
	if _, _, err := f.svc.Login(ctx, "owner", "correct horse battery", "198.51.100.20"); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.sessions.byHash {
		if s.Client.UserAgent != "Firefox/133.0" || s.Client.AddressHint != "198.51.100.0/24" || s.ID == "" {
			t.Fatalf("session = %+v", s)
		}
	}
}
