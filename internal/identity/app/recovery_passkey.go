package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Owner recovery with a passkey (KIN-443). A passwordless (passkey-only) Owner who lost their passkeys enrols a new
// one on the recovery page instead of being forced to set a password. The recovery link from the host shell is the
// proof of identity: the registration challenge is bound to the link (domain.RecoveryChallengeBinding) in place of
// a session, and the link is spent in the same transaction that stores the passkey. An Owner who still has a
// password must replace it (domain.ErrRecoveryPasswordRequired): a leaked password must not survive recovery.

// RecoveryEnrolment registers the Owner's new passkey during recovery; *PasskeyService implements it.
type RecoveryEnrolment interface {
	// BeginRecoveryRegistration issues a register challenge for userID bound to binding; exclude keeps the browser
	// from registering a second credential on an authenticator that already holds a kept passkey.
	BeginRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte, exclude bool) (Registration, error)
	// VerifyRecoveryRegistration consumes that challenge and verifies the authenticator's response; nothing is stored.
	VerifyRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
		challengeID, name string, response []byte) (domain.Passkey, error)
	// StoreRecoveredPasskey stores the verified passkey inside the recovery transaction and audits it.
	StoreRecoveredPasskey(ctx context.Context, u domain.User, p domain.Passkey) error
}

var errNoRecoveryEnrolment = errors.New("identity: passkey enrolment on recovery is not wired")

// CanEnrolPasskey reports whether this service offers passkey enrolment on recovery at all.
func (s *RecoveryService) CanEnrolPasskey() bool { return s.Enrolment != nil }

// BeginRecoveryRegistration implements RecoveryEnrolment.
func (s *PasskeyService) BeginRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
	exclude bool) (Registration, error) {
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return Registration{}, fmt.Errorf("loading user: %w", err)
	}
	existing, err := s.Repo.ListByUser(ctx, userID)
	if err != nil {
		return Registration{}, err
	}
	if !exclude { // the existing passkeys are removed on completion
		existing = nil
	}
	if err := domain.CheckPasskeyLimit(len(existing)); err != nil {
		return Registration{}, err
	}
	return s.issueRegistration(ctx, rp, u, binding, existing)
}

// VerifyRecoveryRegistration implements RecoveryEnrolment.
func (s *PasskeyService) VerifyRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
	challengeID, name string, response []byte) (domain.Passkey, error) {
	_, p, err := s.verifyRegistration(ctx, rp, userID, binding, challengeID, name, response)
	return p, err
}

// StoreRecoveredPasskey implements RecoveryEnrolment.
func (s *PasskeyService) StoreRecoveredPasskey(ctx context.Context, u domain.User, p domain.Passkey) error {
	return s.storePasskey(ctx, u, p, map[string]string{"reason": "owner_recovery"})
}

// recoveryOwnerWithoutPassword resolves the link to its Owner and refuses an Owner who has a password.
func (s *RecoveryService) recoveryOwnerWithoutPassword(ctx context.Context, token string) (domain.User, error) {
	if s.Enrolment == nil {
		return domain.User{}, errNoRecoveryEnrolment
	}
	_, u, err := s.load(ctx, token)
	if err != nil {
		return domain.User{}, err
	}
	if u.HasPassword() {
		return domain.User{}, domain.ErrRecoveryPasswordRequired
	}
	return u, nil
}

// BeginPasskey starts enrolling a new passkey for a passwordless Owner on the recovery page. keepPasskeys is the
// holder's choice for the existing passkeys (kept ones are excluded from the new registration).
func (s *RecoveryService) BeginPasskey(ctx context.Context, rp domain.RelyingParty, token string, keepPasskeys bool) (Registration, error) {
	u, err := s.recoveryOwnerWithoutPassword(ctx, token)
	if err != nil {
		return Registration{}, err
	}
	return s.Enrolment.BeginRecoveryRegistration(ctx, rp, u.ID, domain.RecoveryChallengeBinding(token), keepPasskeys)
}

// CompleteWithPasskey spends the link like Complete, but stores the newly enrolled passkey instead of setting a
// password: all sessions and step-up grants end, Telegram and the old passkeys go unless kept, the alert is queued
// and a new session opens (its plaintext token is returned).
func (s *RecoveryService) CompleteWithPasskey(ctx context.Context, rp domain.RelyingParty, token, challengeID, name string,
	response []byte, opts RecoveryOptions, client string) (string, domain.User, error) {
	u, err := s.recoveryOwnerWithoutPassword(ctx, token)
	if err != nil {
		return "", domain.User{}, err
	}
	p, err := s.Enrolment.VerifyRecoveryRegistration(ctx, rp, u.ID, domain.RecoveryChallengeBinding(token), challengeID, name, response)
	if err != nil {
		return "", domain.User{}, err
	}
	return s.finish(ctx, token, opts, client, recoveryByPasskey, func(ctx context.Context, u domain.User) error {
		if u.HasPassword() { // a password was set meanwhile (e.g. by a still-open session)
			return domain.ErrRecoveryPasswordRequired
		}
		return s.Enrolment.StoreRecoveredPasskey(ctx, u, p)
	})
}
