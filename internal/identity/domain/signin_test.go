package domain

import (
	"errors"
	"testing"
)

func TestSignInGuardKeepsOneWorkingMethod(t *testing.T) {
	t.Parallel()
	last, two := ErrLastSignInMethod, ErrPasskeyOnlyNeedsTwo
	for _, tc := range []struct {
		name   string
		have   SignInMethods
		remove SignInMethod
		want   error
	}{
		{"last passkey while a password exists", SignInMethods{Password: true, Passkeys: 1}, MethodPasskey, nil},
		{"last passkey, nothing else", SignInMethods{Passkeys: 1}, MethodPasskey, last},
		{"password while Telegram is linked", SignInMethods{Password: true, Telegram: true}, MethodPassword, nil},
		{"password, nothing else", SignInMethods{Password: true}, MethodPassword, last},
		{"Telegram while a password exists", SignInMethods{Password: true, Telegram: true}, MethodTelegram, nil},
		{"Telegram, nothing else", SignInMethods{Telegram: true}, MethodTelegram, last},
		{"Telegram while two passkeys exist", SignInMethods{Telegram: true, Passkeys: 2}, MethodTelegram, nil},
		// KIN-443: an account left with passkeys only needs at least two of them.
		{"password with one passkey: passkey-only refused", SignInMethods{Password: true, Passkeys: 1}, MethodPassword, two},
		{"password with two passkeys: passkey-only allowed", SignInMethods{Password: true, Passkeys: 2}, MethodPassword, nil},
		{"password with Telegram and one passkey", SignInMethods{Password: true, Telegram: true, Passkeys: 1}, MethodPassword, nil},
		{"one of two passkeys on a passkey-only account", SignInMethods{Passkeys: 2}, MethodPasskey, two},
		{"one of three passkeys on a passkey-only account", SignInMethods{Passkeys: 3}, MethodPasskey, nil},
		{"one of two passkeys while Telegram is linked", SignInMethods{Telegram: true, Passkeys: 2}, MethodPasskey, nil},
		{"Telegram leaving one passkey", SignInMethods{Telegram: true, Passkeys: 1}, MethodTelegram, two},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.have.CanRemove(tc.remove)
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("CanRemove(%s) on %+v = %v, want %v", tc.remove, tc.have, err, tc.want)
			}
		})
	}
}

func TestSignInMethodsPasskeyOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		have SignInMethods
		want bool
	}{
		{SignInMethods{Passkeys: 2}, true},
		{SignInMethods{Passkeys: 1}, true},
		{SignInMethods{Password: true, Passkeys: 2}, false},
		{SignInMethods{Telegram: true, Passkeys: 2}, false},
		{SignInMethods{}, false},
	} {
		if got := tc.have.PasskeyOnly(); got != tc.want {
			t.Errorf("%+v.PasskeyOnly() = %v, want %v", tc.have, got, tc.want)
		}
	}
}

func TestUserHasPassword(t *testing.T) {
	t.Parallel()
	if (User{}).HasPassword() || !(User{PasswordHash: "$argon2id$x"}).HasPassword() {
		t.Fatal("HasPassword must follow the stored hash")
	}
}
