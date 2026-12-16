package app

import (
	"context"
	"fmt"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Owner recovery with a passkey (KIN-443). An Owner who lost access enrols a new passkey on the recovery page instead
// of setting a password. The recovery link from the host shell is the proof of identity: the registration challenge
// is bound to the link (domain.RecoveryChallengeBinding) in place of a session, and the link is spent in the same
// transaction that stores the passkey. An Owner who has a password may choose this too (owner decision): the
// password is cleared in that transaction, so a possibly leaked password never survives recovery.

// RecoveryEnrolment registers the Owner's new passkey during recovery; *PasskeyService implements it.
type RecoveryEnrolment interface {
	// BeginRecoveryRegistration issues a register challenge for userID bound to binding that records keepPasskeys;
	// kept passkeys are excluded so the browser does not register a second credential on an authenticator that
	// already holds one.
	BeginRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte, keepPasskeys bool) (Registration, error)
	// VerifyRecoveryRegistration consumes that challenge, checks that keepPasskeys is the choice it recorded
	// (domain.ErrRecoveryChoiceChanged) and verifies the authenticator's response; nothing is stored.
	VerifyRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
		challengeID, name string, response []byte, keepPasskeys bool) (domain.Passkey, error)
	// StoreRecoveredPasskey stores the verified passkey inside the recovery transaction and audits it.
	StoreRecoveredPasskey(ctx context.Context, u domain.User, p domain.Passkey) error
}

// errNoRecoveryEnrolment: passkey enrolment on recovery is not wired (e.g. the recover-owner command, or passkeys
// off); the API answers 409 passkeys_unavailable like any other place passkeys cannot work.
var errNoRecoveryEnrolment = &domain.PasskeysUnavailableError{Reason: "not_wired"}

// CanEnrolPasskey reports whether this service offers passkey enrolment on recovery at all.
func (s *RecoveryService) CanEnrolPasskey() bool { return s.Enrolment != nil }

// BeginRecoveryRegistration implements RecoveryEnrolment.
func (s *PasskeyService) BeginRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
	keepPasskeys bool) (Registration, error) {
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return Registration{}, fmt.Errorf("loading user: %w", err)
	}
	existing, err := s.Repo.ListByUser(ctx, userID)
	if err != nil {
		return Registration{}, err
	}
	if !keepPasskeys { // the existing passkeys are removed on completion
		existing = nil
	}
	if err := domain.CheckPasskeyLimit(len(existing)); err != nil {
		return Registration{}, err
	}
	return s.issueRegistration(ctx, rp, u, binding, domain.RecoveryChoiceTag(keepPasskeys), existing)
}

// VerifyRecoveryRegistration implements RecoveryEnrolment.
func (s *PasskeyService) VerifyRecoveryRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
	challengeID, name string, response []byte, keepPasskeys bool) (domain.Passkey, error) {
	_, p, scope, err := s.verifyRegistration(ctx, rp, userID, binding, challengeID, name, response)
	if err != nil {
		return domain.Passkey{}, err
	}
	if err := domain.CheckRecoveryChoice(scope, keepPasskeys); err != nil {
		return domain.Passkey{}, err
	}
	return p, nil
}

// StoreRecoveredPasskey implements RecoveryEnrolment.
func (s *PasskeyService) StoreRecoveredPasskey(ctx context.Context, u domain.User, p domain.Passkey) error {
	return s.storePasskey(ctx, u, p, map[string]string{"reason": "owner_recovery"})
}

// recoveryOwner resolves the link to its Owner for passkey enrolment.
func (s *RecoveryService) recoveryOwner(ctx context.Context, token string) (domain.User, error) {
	if s.Enrolment == nil {
		return domain.User{}, errNoRecoveryEnrolment
	}
	_, u, err := s.load(ctx, token)
	return u, err
}

// BeginPasskey starts enrolling a new passkey for the Owner on the recovery page. keepPasskeys is the holder's
// choice for the existing passkeys; it is bound into the challenge, and the finish must repeat it.
func (s *RecoveryService) BeginPasskey(ctx context.Context, rp domain.RelyingParty, token string, keepPasskeys bool) (Registration, error) {
	u, err := s.recoveryOwner(ctx, token)
	if err != nil {
		return Registration{}, err
	}
	return s.Enrolment.BeginRecoveryRegistration(ctx, rp, u.ID, domain.RecoveryChallengeBinding(token), keepPasskeys)
}

// CompleteWithPasskey spends the link like Complete, but stores the newly enrolled passkey instead of setting a
// password and clears any password the Owner had: all sessions and step-up grants end, Telegram and the old passkeys
// go unless kept, the alert is queued and a new session opens (its plaintext token is returned).
func (s *RecoveryService) CompleteWithPasskey(ctx context.Context, rp domain.RelyingParty, token, challengeID, name string,
	response []byte, opts RecoveryOptions, client string) (string, domain.User, error) {
	u, err := s.recoveryOwner(ctx, token)
	if err != nil {
		return "", domain.User{}, err
	}
	// Fail-safe ordering: the challenge is consumed here, before the transaction, so a refused or replayed response
	// costs only the challenge; the link itself is spent only inside finish's transaction, together with storing
	// the passkey. Any failure after this point leaves the link usable for another attempt.
	p, err := s.Enrolment.VerifyRecoveryRegistration(ctx, rp, u.ID, domain.RecoveryChallengeBinding(token), challengeID,
		name, response, opts.KeepPasskeys)
	if err != nil {
		return "", domain.User{}, err
	}
	return s.finish(ctx, token, opts, client, recoveryByPasskey, func(ctx context.Context, u domain.User) (map[string]string, error) {
		removed := u.HasPassword() // re-read in the transaction
		if removed {
			if err := s.Accounts.SetPassword(ctx, u.ID, "", false); err != nil {
				return nil, fmt.Errorf("removing password: %w", err)
			}
		}
		if err := s.Enrolment.StoreRecoveredPasskey(ctx, u, p); err != nil {
			return nil, err
		}
		return map[string]string{"passwordRemoved": strconv.FormatBool(removed)}, nil
	})
}
