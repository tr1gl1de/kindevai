package domain

import "errors"

// ErrLastSignInMethod refuses removing a user's last working sign-in method (KIN-149).
var ErrLastSignInMethod = errors.New("cannot remove the last sign-in method")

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

// CanRemove reports whether one method of kind k may be removed: at least one working method must remain.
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
	return nil
}

// HasPassword reports whether the account can sign in with a password; a passwordless account stores no hash.
func (u User) HasPassword() bool { return u.PasswordHash != "" }
