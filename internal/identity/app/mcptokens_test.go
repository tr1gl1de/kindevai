package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

type mcpFake struct {
	app.MCPTokenRepository
	tokens []domain.MCPToken
	user   domain.User
	touch  int
}

func (f *mcpFake) ByHash(_ context.Context, h []byte) (domain.MCPToken, error) {
	for _, t := range f.tokens {
		if string(t.Hash) == string(h) {
			return t, nil
		}
	}
	return domain.MCPToken{}, domain.ErrNotFound
}
func (f *mcpFake) ByUser(context.Context, string) ([]domain.MCPToken, error) { return f.tokens, nil }
func (f *mcpFake) Create(_ context.Context, t domain.MCPToken) error {
	f.tokens = append(f.tokens, t)
	return nil
}
func (f *mcpFake) Touch(_ context.Context, id string, at time.Time) error {
	f.touch++
	for i := range f.tokens {
		if f.tokens[i].ID == id {
			f.tokens[i].LastUsedAt = &at
		}
	}
	return nil
}
func (f *mcpFake) ByLogin(context.Context, domain.Login) (domain.User, error) { return f.user, nil }
func (f *mcpFake) ByID(context.Context, string) (domain.User, error)          { return f.user, nil }
func (f *mcpFake) Visible(context.Context, auth.Principal) ([]app.ProjectRef, error) {
	return []app.ProjectRef{{ID: "p1", Name: "Shop"}}, nil
}
func (f *mcpFake) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (f *mcpFake) Record(context.Context, auditapp.Entry) error                   { return nil }

func TestMCPTokenExpiryOwnerStateAndLimit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	f := &mcpFake{user: domain.User{ID: "u1", Login: "mia", Role: domain.RoleUser}}
	s := &app.MCPTokenService{Tokens: f, Users: f, Projects: f, Tx: f, Audit: f, Rand: rand.Reader,
		Now: func() time.Time { return now }}
	p := auth.Principal{UserID: "u1", Login: "mia"}
	ctx := t.Context()

	var ve *domain.ValidationError
	if _, _, err := s.Create(ctx, p, domain.MCPTokenSpec{Name: "a", Mode: domain.MCPRead, ProjectIDs: []string{"p2"}}); !errors.As(err, &ve) || ve.Code != "unknown_project" {
		t.Fatalf("a project the user does not see: %v", err)
	}
	days := 1
	value, _, err := s.Create(ctx, p, domain.MCPTokenSpec{Name: "a", Mode: domain.MCPRead, AllProjects: true, ExpiresInDays: &days})
	if err != nil {
		t.Fatal(err)
	}
	try := func() error { _, _, err := s.Authenticate(ctx, value); return err }
	for range 3 { // last use is written once a minute, not on every call
		if err := try(); err != nil {
			t.Fatal(err)
		}
	}
	if f.touch != 1 {
		t.Fatalf("touched %d times", f.touch)
	}
	for name, change := range map[string]func(){
		"disabled owner":     func() { f.user.Disabled = true },
		"temporary password": func() { f.user.MustChangePassword = true },
		"expired":            func() { now = now.Add(24 * time.Hour) },
	} {
		before, at := f.user, now
		change()
		if err := try(); !errors.Is(err, app.ErrMCPTokenInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		f.user, now = before, at
	}
	for range domain.MaxMCPTokens - 1 {
		if _, _, err := s.Create(ctx, p, domain.MCPTokenSpec{Name: "a", Mode: domain.MCPRead, AllProjects: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Create(ctx, p, domain.MCPTokenSpec{Name: "a", Mode: domain.MCPRead, AllProjects: true}); !errors.Is(err, app.ErrMCPTokenLimit) {
		t.Fatalf("limit: %v", err)
	}
}
