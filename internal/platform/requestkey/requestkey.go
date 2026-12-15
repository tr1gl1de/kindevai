// Package requestkey is the idempotency key of one "create" submission (KIN-397): the client makes it with the form's
// draft and sends it with every try, so a retry after a lost answer gets what the first try created instead of a
// second one. A key counts per project and creator, for Window.
package requestkey

import (
	"errors"
	"time"
)

// Window is how long a key stands for what it created; after it the same key creates anew.
const Window = 24 * time.Hour

// Bounds of a key: a UUID fits, a guessable counter does not.
const (
	MinLen = 8
	MaxLen = 64
)

// ErrInvalid: the key is not 8–64 letters, digits, '-' or '_'.
var ErrInvalid = errors.New("invalid request key")

// Valid accepts "" (no key: every try creates) and keys of MinLen..MaxLen ASCII letters, digits, '-' and '_'.
func Valid(k string) error {
	if k == "" {
		return nil
	}
	if len(k) < MinLen || len(k) > MaxLen {
		return ErrInvalid
	}
	for _, c := range []byte(k) {
		if !keyByte(c) {
			return ErrInvalid
		}
	}
	return nil
}

func keyByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_'
}

// Live says whether a key used at `at` still stands for what it created at `now`.
func Live(at, now time.Time) bool { return now.Sub(at) < Window }
