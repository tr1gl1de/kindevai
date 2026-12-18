package app

import (
	"context"
	"errors"
)

// ErrPasswordCheckLimited means too many token-against-password comparisons (KIN-388); the API answers 429.
var ErrPasswordCheckLimited = errors.New("too many password checks")

// Allower is a rate limiter (internal/platform/ratelimit.Limiter).
type Allower interface{ Allow(key string) bool }

type clientKey struct{}

// WithClient names the caller's address for the per-address limit of the password check.
func WithClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, clientKey{}, client)
}

// LimitedPasswordMatcher charges one attempt per comparison (a raw and a trimmed candidate are two) on a per-account
// and a per-address bucket before it asks Next. The buckets are separate from the sign-in limiters on purpose: token
// saves cannot lock the owner out of signing in, and failed sign-ins by an attacker cannot block token saves; the
// limits equal the sign-in ones, so this form is no faster a way to guess the password than the login form.
type LimitedPasswordMatcher struct {
	Next    PasswordMatcher
	Account Allower
	Client  Allower
}

// Matches fails with ErrPasswordCheckLimited when either bucket is empty (nil buckets refuse: never unlimited).
func (m LimitedPasswordMatcher) Matches(ctx context.Context, userID, candidate string) (bool, error) {
	client, _ := ctx.Value(clientKey{}).(string)
	if m.Account == nil || m.Client == nil || !m.Client.Allow(client) || !m.Account.Allow(userID) {
		return false, ErrPasswordCheckLimited
	}
	return m.Next.Matches(ctx, userID, candidate)
}
