package domain

import (
	"errors"
	"testing"
)

func TestSignInGuardKeepsOneWorkingMethod(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		have    SignInMethods
		remove  SignInMethod
		wantErr bool
	}{
		{"last passkey while a password exists", SignInMethods{Password: true, Passkeys: 1}, MethodPasskey, false},
		{"one of two passkeys, no password", SignInMethods{Passkeys: 2}, MethodPasskey, false},
		{"last passkey, nothing else", SignInMethods{Passkeys: 1}, MethodPasskey, true},
		{"password while Telegram is linked", SignInMethods{Password: true, Telegram: true}, MethodPassword, false},
		{"password while a passkey exists", SignInMethods{Password: true, Passkeys: 1}, MethodPassword, false},
		{"password, nothing else", SignInMethods{Password: true}, MethodPassword, true},
		{"Telegram while a password exists", SignInMethods{Password: true, Telegram: true}, MethodTelegram, false},
		{"Telegram, nothing else", SignInMethods{Telegram: true}, MethodTelegram, true},
		{"Telegram while a passkey exists", SignInMethods{Telegram: true, Passkeys: 1}, MethodTelegram, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.have.CanRemove(tc.remove)
			if got := errors.Is(err, ErrLastSignInMethod); got != tc.wantErr {
				t.Fatalf("CanRemove(%s) on %+v = %v, want last-method error %v", tc.remove, tc.have, err, tc.wantErr)
			}
		})
	}
}

func TestUserHasPassword(t *testing.T) {
	t.Parallel()
	if (User{}).HasPassword() || !(User{PasswordHash: "$argon2id$x"}).HasPassword() {
		t.Fatal("HasPassword must follow the stored hash")
	}
}
