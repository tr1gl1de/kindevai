package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Reasons recorded with auth.step_up_denied for passkeys (KIN-152).
const (
	denyPasskeyInvalid = "passkey_invalid"
	denySignCount      = "sign_count"
	denyChallenge      = "challenge_invalid" // unknown, used, expired, another session's or another purpose's
	denyScope          = "scope_mismatch"
)

// StepUpPasskeys is the passkey store as step-up uses it (*sqlite.PasskeyRepository).
type StepUpPasskeys interface {
	ListByUser(ctx context.Context, userID string) ([]domain.Passkey, error)
	UserHandle(ctx context.Context, userID string) ([]byte, error)
	CreateChallenge(ctx context.Context, c domain.Challenge) error
	ConsumeChallenge(ctx context.Context, idHash []byte, userID string, sessionHash []byte,
		purpose domain.ChallengePurpose, now time.Time) (domain.Challenge, error)
	DeleteExpiredChallenges(ctx context.Context, now time.Time) error
	// RecordUse stores the counter and backup state of a successful assertion and its time.
	RecordUse(ctx context.Context, userID, id string, signCount uint32, backupState bool, at time.Time) error
}

// PasskeyAssertion runs the WebAuthn authentication ceremony (an adapter over a WebAuthn library).
type PasskeyAssertion interface {
	// RequestOptions returns the JSON for navigator.credentials.get() with the given challenge, user verification
	// required and allowCredentials = allow (empty: a discoverable sign-in).
	RequestOptions(rp domain.RelyingParty, challenge []byte, allow []domain.Passkey) (json.RawMessage, error)
	// VerifyAssertion checks an assertion response against the challenge, RP ID, origins and the public key of
	// one of creds (the user's own); any failure is domain.ErrPasskeyInvalid.
	VerifyAssertion(rp domain.RelyingParty, u PasskeyUser, challenge []byte, creds []domain.Passkey,
		response []byte) (domain.PasskeyAssertion, error)
}

// PasskeyStepUp is what BeginPasskey hands the browser.
type PasskeyStepUp struct {
	ChallengeID string
	Scope       domain.StepUpScope
	ExpiresAt   time.Time
	Options     json.RawMessage
}

// hasPasskey reports whether the passkey method can work for userID (store configured, ≥1 passkey).
func (s *StepUpService) hasPasskey(ctx context.Context, userID string) (bool, error) {
	if s.Passkeys == nil || s.Assertions == nil {
		return false, nil
	}
	keys, err := s.Passkeys.ListByUser(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("listing passkeys: %w", err)
	}
	return len(keys) > 0, nil
}

// BeginPasskey issues a step-up WebAuthn challenge bound to the user, the session sessionHash and scope, valid
// for domain.StepUpChallengeTTL; the options allow only the user's own credentials and require user verification.
func (s *StepUpService) BeginPasskey(ctx context.Context, rp domain.RelyingParty, actor auth.Principal, sessionHash []byte,
	scope string) (PasskeyStepUp, error) {
	sc, err := domain.NewStepUpScope(scope)
	if err != nil {
		return PasskeyStepUp{}, err
	}
	if len(sessionHash) == 0 {
		return PasskeyStepUp{}, domain.ErrUnauthenticated
	}
	if s.Passkeys == nil || s.Assertions == nil {
		return PasskeyStepUp{}, domain.ErrStepUpMethodNotAllowed
	}
	keys, err := s.Passkeys.ListByUser(ctx, actor.UserID)
	if err != nil {
		return PasskeyStepUp{}, fmt.Errorf("listing passkeys: %w", err)
	}
	if len(keys) == 0 {
		return PasskeyStepUp{}, domain.ErrStepUpMethodNotAllowed
	}
	now := s.Now()
	if err := s.Passkeys.DeleteExpiredChallenges(ctx, now); err != nil { // housekeeping must not block step-up
		s.logger().Warn("purging passkey challenges", "err", err)
	}
	id, ch, err := domain.NewChallenge(s.Rand, domain.PurposeStepUp, actor.UserID, sessionHash, string(sc), now)
	if err != nil {
		return PasskeyStepUp{}, err
	}
	opts, err := s.Assertions.RequestOptions(rp, ch.Value, keys)
	if err != nil {
		return PasskeyStepUp{}, fmt.Errorf("request options: %w", err)
	}
	if err := s.Passkeys.CreateChallenge(ctx, ch); err != nil {
		return PasskeyStepUp{}, err
	}
	return PasskeyStepUp{ChallengeID: id, Scope: sc, ExpiresAt: ch.ExpiresAt, Options: opts}, nil
}

// FinishPasskey consumes the step-up challenge (single use; same user, session and purpose; unexpired; issued for
// scope — otherwise domain.ErrStepUpRequired), verifies the assertion against the user's own passkeys and the
// signature counter (domain.ErrPasskeyInvalid, audited as denied) and creates the same single-use grant as the
// other methods, updating the passkey's counter and last use in the same transaction.
func (s *StepUpService) FinishPasskey(ctx context.Context, rp domain.RelyingParty, actor auth.Principal, sessionHash []byte,
	scope, challengeID string, response []byte, client string) (domain.StepUpGrant, error) {
	sc, err := domain.NewStepUpScope(scope)
	if err != nil {
		return domain.StepUpGrant{}, err
	}
	if len(sessionHash) == 0 {
		return domain.StepUpGrant{}, domain.ErrUnauthenticated
	}
	if s.Passkeys == nil || s.Assertions == nil {
		return domain.StepUpGrant{}, domain.ErrStepUpMethodNotAllowed
	}
	actorEntry := auditapp.UserActor(actor)
	details := map[string]string{"ip": client}
	audit := func(reason string, extra map[string]string) {
		for k, v := range extra {
			details[k] = v
		}
		if err := s.inTx(ctx, func(ctx context.Context) error {
			return s.recordDenied(ctx, actorEntry, actor.UserID, domain.StepUpPasskey, sc, reason, details)
		}); err != nil {
			s.logger().Error("recording denied step-up", "err", err)
		}
	}
	deny := func(reason string, extra map[string]string) (domain.StepUpGrant, error) {
		audit(reason, extra)
		return domain.StepUpGrant{}, domain.ErrPasskeyInvalid
	}
	now := s.Now()
	ch, err := s.Passkeys.ConsumeChallenge(ctx, domain.HashChallengeID(challengeID), actor.UserID, sessionHash,
		domain.PurposeStepUp, now)
	if errors.Is(err, domain.ErrChallengeInvalid) {
		audit(denyChallenge, nil)
		return domain.StepUpGrant{}, domain.ErrStepUpRequired
	}
	if err != nil {
		return domain.StepUpGrant{}, err
	}
	if ch.Scope != string(sc) { // an assertion for one action never confirms another; the challenge is spent
		audit(denyScope, map[string]string{"challengeScope": ch.Scope})
		return domain.StepUpGrant{}, domain.ErrStepUpRequired
	}
	keys, err := s.Passkeys.ListByUser(ctx, actor.UserID)
	if err != nil {
		return domain.StepUpGrant{}, fmt.Errorf("listing passkeys: %w", err)
	}
	handle, err := s.Passkeys.UserHandle(ctx, actor.UserID)
	if err != nil {
		return domain.StepUpGrant{}, fmt.Errorf("loading user handle: %w", err)
	}
	res, err := s.Assertions.VerifyAssertion(rp, PasskeyUser{Handle: handle, Name: actor.Login}, ch.Value, keys, response)
	if errors.Is(err, domain.ErrPasskeyInvalid) {
		return deny(denyPasskeyInvalid, nil)
	}
	if err != nil {
		return domain.StepUpGrant{}, err
	}
	var used domain.Passkey
	for _, k := range keys {
		if bytes.Equal(k.CredentialID, res.CredentialID) {
			used = k
		}
	}
	if used.ID == "" { // the ceremony checks this already; never grant on a credential we do not hold
		return deny(denyPasskeyInvalid, nil)
	}
	passkey := map[string]string{"passkeyId": used.ID, "name": string(used.Name)}
	if err := domain.CheckSignCount(used.SignCount, res.SignCount); err != nil {
		return deny(denySignCount, passkey)
	}
	for k, v := range passkey {
		details[k] = v
	}
	var g domain.StepUpGrant
	err = s.inTx(ctx, func(ctx context.Context) error {
		if err := s.Passkeys.RecordUse(ctx, actor.UserID, used.ID, res.SignCount, res.BackupState, now); err != nil {
			return err
		}
		var err error
		g, err = s.grant(ctx, actorEntry, sessionHash, actor.UserID, sc, domain.StepUpPasskey, details)
		return err
	})
	if errors.Is(err, domain.ErrPasskeyCloned) { // a concurrent assertion recorded the same counter first
		return deny(denySignCount, nil) // details already carry the passkey
	}
	return g, err
}
