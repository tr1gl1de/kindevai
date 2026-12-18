package domain

import "errors"

// ErrLastSignInMethod refuses removing a user's last working sign-in method (KIN-149).
var ErrLastSignInMethod = errors.New("cannot remove the last sign-in method")

// ErrPasskeyOnlyNeedsTwo refuses a change that would leave an account signing in with passkeys only, but with fewer
// than PasskeyOnlyMinPasskeys of them (KIN-443): losing the one device would lock the user out.
var ErrPasskeyOnlyNeedsTwo = errors.New("passkey-only sign-in needs at least two passkeys")

// PasskeyOnlyMinPasskeys is how many passkeys an account needs to sign in with passkeys only (owner default
// 2026-12-16). Passkey-only sign-in is opt-in: the user removes the password; it is never removed automatically.
const PasskeyOnlyMinPasskeys = 2

// SignInMethod is a kind of credential a user signs in with. Accounts may be passwordless (owner decision
// 2026-12-07): any one working method is enough.
type SignInMethod string

const (
	MethodPassword SignInMethod = "password"
	MethodPasskey  SignInMethod = "passkey"
	MethodTelegram SignInMethod = "telegram" // a linked Telegram account (Mini App / Telegram Login)
)

// SignInMethods counts a user's working sign-in methods by kind.
type SignInMethods struct {
	Password bool
	Passkeys int
	Telegram bool
}

// Count is the number of working methods.
func (m SignInMethods) Count() int {
	n := m.Passkeys
	if m.Password {
		n++
	}
	if m.Telegram {
		n++
	}
	return n
}

// PasskeyOnly reports whether the account signs in with passkeys only: no password and no linked Telegram.
func (m SignInMethods) PasskeyOnly() bool { return !m.Password && !m.Telegram && m.Passkeys > 0 }

// CanRemove reports whether one method of kind k may be removed: at least one working method must remain
// (ErrLastSignInMethod), and an account left with passkeys only must keep at least PasskeyOnlyMinPasskeys of them
// (ErrPasskeyOnlyNeedsTwo, KIN-443). Accounts that keep a password or a Telegram link are not affected.
func (m SignInMethods) CanRemove(k SignInMethod) error {
	switch k {
	case MethodPassword:
		m.Password = false
	case MethodTelegram:
		m.Telegram = false
	case MethodPasskey:
		m.Passkeys = max(m.Passkeys-1, 0)
	}
	if m.Count() == 0 {
		return ErrLastSignInMethod
	}
	if m.PasskeyOnly() && m.Passkeys < PasskeyOnlyMinPasskeys {
		return ErrPasskeyOnlyNeedsTwo
	}
	return nil
}

// HasPassword reports whether the account can sign in with a password; a passwordless account stores no hash.
func (u User) HasPassword() bool { return u.PasswordHash != "" }
