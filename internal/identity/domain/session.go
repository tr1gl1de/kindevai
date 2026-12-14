package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// SessionIdleTTL ends a session after this long without requests.
	SessionIdleTTL = 12 * time.Hour
	// SessionMaxAge ends a session this long after login, however active.
	SessionMaxAge = 7 * 24 * time.Hour
	// sessionTouchEvery throttles last-seen writes.
	sessionTouchEvery = time.Minute
)

// ErrInvalidCredentials covers unknown login, wrong password and disabled account alike.
var ErrInvalidCredentials = errors.New("invalid login or password")

// ErrPasswordAlreadySet: a first password was requested for an account that has one by now (KIN-170).
var ErrPasswordAlreadySet = errors.New("the account already has a password")

// ErrPasswordNotSet: removing the password of an account that has none (KIN-151).
var ErrPasswordNotSet = errors.New("the account has no password")

// ErrUnauthenticated means the request has no valid session.
var ErrUnauthenticated = errors.New("not authenticated")

// Session is a server-side login session. Only the hash of its bearer token is stored.
type Session struct {
	// ID is the session's public name in the sessions list (KIN-176): random, unrelated to the token and its hash.
	ID         string
	TokenHash  []byte
	UserID     string
	CreatedAt  time.Time
	LastSeenAt time.Time
	Via        SessionVia
	Client     SessionClient // the browser that opened the session (KIN-176)
}

// SessionVia records how a session was opened.
type SessionVia string

const (
	ViaPassword SessionVia = "password"
	ViaTelegram SessionVia = "telegram" // Mini App initData; revoked when Telegram is unlinked
	// ViaTelegramWeb is Telegram Login on the website (cookie kd_session); also revoked when Telegram is unlinked.
	ViaTelegramWeb SessionVia = "telegram_web"
	// ViaPasskey is a passwordless sign-in with a passkey (KIN-150, cookie kd_session).
	ViaPasskey SessionVia = "passkey"
)

// MiniApp reports whether the session was opened from the Telegram Mini App (initData). Such a session acts on the
// account like a website session but needs a step-up grant to remove a passkey (KIN-177).
func (s Session) MiniApp() bool { return s.Via == ViaTelegram }

// NewSession creates a session for userID and returns its plaintext token (for the cookie) and stored form.
func NewSession(rnd io.Reader, userID string, now time.Time) (string, Session, error) {
	var b [32 + 16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return "", Session{}, fmt.Errorf("generating session token: %w", err)
	}
	plain := base64.RawURLEncoding.EncodeToString(b[:32])
	return plain, Session{ID: hex.EncodeToString(b[32:]), TokenHash: HashSessionToken(plain), UserID: userID,
		CreatedAt: now, LastSeenAt: now, Via: ViaPassword}, nil
}

// HashSessionToken is the lookup key for a presented token.
func HashSessionToken(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// Valid reports whether the session may be used at now (idle and absolute limits).
func (s Session) Valid(now time.Time) bool {
	return now.Before(s.LastSeenAt.Add(SessionIdleTTL)) && now.Before(s.CreatedAt.Add(SessionMaxAge))
}

// NeedsTouch reports whether LastSeenAt is stale enough to be worth a write.
func (s Session) NeedsTouch(now time.Time) bool { return now.Sub(s.LastSeenAt) >= sessionTouchEvery }

// ExpiresAt is when the session ends if it is not used after lastSeen.
func (s Session) ExpiresAt(lastSeen time.Time) time.Time {
	idle := lastSeen.Add(SessionIdleTTL)
	if abs := s.CreatedAt.Add(SessionMaxAge); abs.Before(idle) {
		return abs
	}
	return idle
}
