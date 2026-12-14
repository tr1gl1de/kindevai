package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// TelegramLinks reports a user's linked Telegram account (domain.ErrNotFound without one).
type TelegramLinks interface {
	IdentityByUser(ctx context.Context, userID string) (domain.TelegramIdentity, error)
}

// PasskeyCounter counts a user's registered passkeys (KIN-147 plugs its credential store in here).
type PasskeyCounter interface {
	CountByUser(ctx context.Context, userID string) (int, error)
}

// SignInGuard keeps every user with at least one working sign-in method (KIN-149; accounts may be passwordless).
// Every use case that removes a password, a passkey or a Telegram link calls CheckRemoval inside its transaction,
// so concurrent removals cannot both pass.
type SignInGuard struct {
	Users    UserRepository
	Telegram TelegramLinks  // nil: Telegram is not counted
	Passkeys PasskeyCounter // nil: no passkeys (until KIN-147 wires its store)
}

// Methods counts the user's working sign-in methods.
func (g *SignInGuard) Methods(ctx context.Context, userID string) (domain.SignInMethods, error) {
	u, err := g.Users.ByID(ctx, userID)
	if err != nil {
		return domain.SignInMethods{}, err
	}
	m := domain.SignInMethods{Password: u.HasPassword()}
	if g.Telegram != nil {
		_, err := g.Telegram.IdentityByUser(ctx, userID)
		switch {
		case err == nil:
			m.Telegram = true
		case !errors.Is(err, domain.ErrNotFound):
			return domain.SignInMethods{}, fmt.Errorf("loading Telegram link: %w", err)
		}
	}
	if g.Passkeys != nil {
		if m.Passkeys, err = g.Passkeys.CountByUser(ctx, userID); err != nil {
			return domain.SignInMethods{}, fmt.Errorf("counting passkeys: %w", err)
		}
	}
	return m, nil
}

// CheckRemoval returns domain.ErrLastSignInMethod if removing one method of kind k would leave the user none.
func (g *SignInGuard) CheckRemoval(ctx context.Context, userID string, k domain.SignInMethod) error {
	m, err := g.Methods(ctx, userID)
	if err != nil {
		return err
	}
	return m.CanRemove(k)
}
