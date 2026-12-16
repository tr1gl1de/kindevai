package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Audit kinds for passkeys (KIN-147). Details carry the passkey name and authenticator AAGUID, never key material.
//
//nolint:gosec // G101: audit kind names, not credentials
const (
	KindPasskeyRegistered = "auth.passkey_registered"
	KindPasskeyRenamed    = "auth.passkey_renamed"
	KindPasskeyRevoked    = "auth.passkey_revoked"
	// KindPasskeyCloneSuspected: sign-in saw a signature counter that did not advance (KIN-150).
	KindPasskeyCloneSuspected = "auth.passkey_clone_suspected"
	// KindPasskeyOnlyEnabled: removing the password left the account with passkeys only (KIN-443).
	KindPasskeyOnlyEnabled = "auth.passkey_only_enabled"
)

// PasskeyRepository stores user handles, credentials and challenges.
type PasskeyRepository interface {
	UserHandle(ctx context.Context, userID string) ([]byte, error)
	EnsureUserHandle(ctx context.Context, userID string, handle []byte) ([]byte, error)
	ListByUser(ctx context.Context, userID string) ([]domain.Passkey, error)
	CountByUser(ctx context.Context, userID string) (int, error)
	ByID(ctx context.Context, userID, id string) (domain.Passkey, error)
	Create(ctx context.Context, p domain.Passkey) error
	Rename(ctx context.Context, userID, id string, name domain.PasskeyName) error
	Delete(ctx context.Context, userID, id string) error
	CreateChallenge(ctx context.Context, c domain.Challenge) error
	ConsumeChallenge(ctx context.Context, idHash []byte, userID string, sessionHash []byte,
		purpose domain.ChallengePurpose, now time.Time) (domain.Challenge, error)
	DeleteExpiredChallenges(ctx context.Context, now time.Time) error
	// Sign-in (KIN-150).
	ByCredentialID(ctx context.Context, credentialID []byte) (domain.Passkey, error)
	RecordUse(ctx context.Context, userID, id string, signCount uint32, backupState bool, at time.Time) error
	MarkSuspectedClone(ctx context.Context, id string, at time.Time) (bool, error)
}

// ScopePasskeyRegister is the step-up scope that re-authenticates a passkey registration (KIN-171).
const ScopePasskeyRegister = "passkey:register"

// ScopePasskeyRevoke is the step-up scope a Telegram Mini App session needs to remove a passkey (KIN-177).
const ScopePasskeyRevoke = "passkey:revoke"

// PasskeyUser is the account as a WebAuthn ceremony sees it.
type PasskeyUser struct {
	Handle []byte
	Name   string
}

// PasskeyCeremony runs the WebAuthn protocol (an adapter over a WebAuthn library).
type PasskeyCeremony interface {
	// CreationOptions returns the JSON for navigator.credentials.create() with the given challenge, excluding the
	// user's existing credentials.
	CreationOptions(rp domain.RelyingParty, u PasskeyUser, challenge []byte, exclude []domain.Passkey) (json.RawMessage, error)
	// VerifyCreation checks an attestation response against the challenge, RP ID and origins; any failure is
	// domain.ErrPasskeyInvalid. The returned passkey has only the credential fields set.
	VerifyCreation(rp domain.RelyingParty, u PasskeyUser, challenge []byte, response []byte) (domain.Passkey, error)
	// RequestOptions returns the JSON for navigator.credentials.get(); no allowed passkeys = a discoverable
	// sign-in (KIN-150).
	RequestOptions(rp domain.RelyingParty, challenge []byte, allow []domain.Passkey) (json.RawMessage, error)
	// VerifyDiscoverable checks a sign-in response against the challenge, RP ID and origins with the passkey find
	// returns for the presented credential id and user handle; any failure is domain.ErrPasskeyInvalid, except
	// that find's own errors other than domain.ErrNotFound (storage failures) are returned as they are.
	VerifyDiscoverable(rp domain.RelyingParty, challenge, response []byte,
		find func(credentialID, userHandle []byte) (PasskeyUser, domain.Passkey, error)) (domain.PasskeyAssertion, error)
}

// SignInMethodGuard keeps a user with at least one way to sign in (*SignInGuard, KIN-149); it runs inside the
// removal transaction and answers domain.ErrLastSignInMethod to refuse.
type SignInMethodGuard interface {
	CheckRemoval(ctx context.Context, userID string, k domain.SignInMethod) error
}

// PasskeyService registers and manages a signed-in user's passkeys (KIN-147) and signs in with them (KIN-150).
type PasskeyService struct {
	Repo      PasskeyRepository
	Ceremony  PasskeyCeremony
	Users     UserRepository
	Sessions  SessionRepository
	Passwords PasswordVerifier
	// StepUp, if set, lets a fresh step-up grant for ScopePasskeyRegister re-authenticate a registration (KIN-171).
	StepUp StepUpConsumer
	Guard  SignInMethodGuard // nil: password and passkeys are counted, a Telegram link is not (refuses more, never less)
	Tx     TxRunner
	Audit  AuditLog
	Outbox Outbox // optional: no suspected-clone alert without it (KIN-150)
	Now    func() time.Time
	Rand   io.Reader
	NewID  func() string
	Logger *slog.Logger // optional

	// GrantRevoker, if set, revokes the user's step-up grants and challenges when a passkey is removed (KIN-440).
	GrantRevoker StepUpRevoker
}

// Registration is what BeginRegistration hands the browser: the opaque challenge id and creation options.
type Registration struct {
	ChallengeID string
	Options     json.RawMessage
}

// List returns the user's passkeys.
func (s *PasskeyService) List(ctx context.Context, userID string) ([]domain.Passkey, error) {
	return s.Repo.ListByUser(ctx, userID)
}

// BeginRegistration issues a register challenge bound to the user and session. Adding a sign-in method needs
// proof of identity: the re-entered password, a session opened within domain.RecentSignInWindow (an account may
// have no password), or the session's fresh step-up grant for ScopePasskeyRegister (KIN-171, used up here).
func (s *PasskeyService) BeginRegistration(ctx context.Context, rp domain.RelyingParty, userID string, sessionHash []byte,
	password string) (Registration, error) {
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return Registration{}, fmt.Errorf("loading user: %w", err)
	}
	existing, err := s.Repo.ListByUser(ctx, userID)
	if err != nil {
		return Registration{}, err
	}
	// The limit is checked first so that a full account does not use up a step-up grant (KIN-171).
	if err := domain.CheckPasskeyLimit(len(existing)); err != nil {
		return Registration{}, err
	}
	if err := s.reauthenticate(ctx, u, sessionHash, password); err != nil {
		return Registration{}, err
	}
	return s.issueRegistration(ctx, rp, u, sessionHash, "", existing)
}

// issueRegistration stores a register challenge for u bound to binding (a session hash, or the recovery link's
// binding in KIN-443) and scope (the recovery choice; "" otherwise), and returns the creation options that exclude
// the passkeys in exclude.
func (s *PasskeyService) issueRegistration(ctx context.Context, rp domain.RelyingParty, u domain.User, binding []byte, scope string,
	exclude []domain.Passkey) (Registration, error) {
	userID := u.ID
	now := s.Now()
	if err := s.Repo.DeleteExpiredChallenges(ctx, now); err != nil { // housekeeping must not block registration
		s.logger().Warn("purging passkey challenges", "err", err)
	}
	fresh, err := domain.NewUserHandle(s.Rand)
	if err != nil {
		return Registration{}, err
	}
	handle, err := s.Repo.EnsureUserHandle(ctx, userID, fresh)
	if err != nil {
		return Registration{}, err
	}
	id, ch, err := domain.NewChallenge(s.Rand, domain.PurposeRegister, userID, binding, scope, now)
	if err != nil {
		return Registration{}, err
	}
	opts, err := s.Ceremony.CreationOptions(rp, PasskeyUser{Handle: handle, Name: string(u.Login)}, ch.Value, exclude)
	if err != nil {
		return Registration{}, fmt.Errorf("creation options: %w", err)
	}
	if err := s.Repo.CreateChallenge(ctx, ch); err != nil {
		return Registration{}, err
	}
	return Registration{ChallengeID: id, Options: opts}, nil
}

func (s *PasskeyService) reauthenticate(ctx context.Context, u domain.User, sessionHash []byte, password string) error {
	if password != "" {
		if !u.HasPassword() {
			s.Passwords.DummyVerify(ctx, password)
			return domain.ErrReauthFailed
		}
		ok, err := s.Passwords.Verify(ctx, u.PasswordHash, password)
		if err != nil {
			return fmt.Errorf("verifying password: %w", err)
		}
		if !ok {
			return domain.ErrReauthFailed
		}
		return nil
	}
	sess, err := s.Sessions.ByTokenHash(ctx, sessionHash)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ErrReauthRequired
	}
	if err != nil {
		return fmt.Errorf("loading session: %w", err)
	}
	if sess.UserID != u.ID {
		return domain.ErrReauthRequired
	}
	if sess.RecentSignIn(s.Now()) {
		return nil
	}
	if s.StepUp == nil {
		return domain.ErrReauthRequired
	}
	switch err := s.StepUp.Consume(ctx, sessionHash, ScopePasskeyRegister); {
	case errors.Is(err, domain.ErrStepUpRequired):
		return domain.ErrReauthRequired
	case err != nil:
		return fmt.Errorf("consuming step-up grant: %w", err)
	}
	return nil
}

// FinishRegistration consumes the challenge (single use, same user, session and purpose, unexpired), verifies the
// authenticator's response and stores the passkey with its audit event in one transaction.
func (s *PasskeyService) FinishRegistration(ctx context.Context, rp domain.RelyingParty, userID string, sessionHash []byte,
	challengeID, name string, response []byte) (domain.Passkey, error) {
	u, p, _, err := s.verifyRegistration(ctx, rp, userID, sessionHash, challengeID, name, response)
	if err != nil {
		return domain.Passkey{}, err
	}
	if err := s.inTx(ctx, func(ctx context.Context) error { return s.storePasskey(ctx, u, p, nil) }); err != nil {
		return domain.Passkey{}, err
	}
	return p, nil
}

// verifyRegistration consumes the register challenge bound to userID and binding, verifies the authenticator's
// response and returns the user, the passkey to store (not stored yet) and the challenge's scope.
func (s *PasskeyService) verifyRegistration(ctx context.Context, rp domain.RelyingParty, userID string, binding []byte,
	challengeID, name string, response []byte) (domain.User, domain.Passkey, string, error) {
	fail := func(err error) (domain.User, domain.Passkey, string, error) {
		return domain.User{}, domain.Passkey{}, "", err
	}
	if name == "" {
		name = "Passkey"
	}
	pn, err := domain.NewPasskeyName(name)
	if err != nil {
		return fail(err)
	}
	now := s.Now()
	ch, err := s.Repo.ConsumeChallenge(ctx, domain.HashChallengeID(challengeID), userID, binding, domain.PurposeRegister, now)
	if err != nil {
		return fail(err)
	}
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return fail(fmt.Errorf("loading user: %w", err))
	}
	handle, err := s.Repo.UserHandle(ctx, userID)
	if err != nil {
		return fail(fmt.Errorf("loading user handle: %w", err))
	}
	p, err := s.Ceremony.VerifyCreation(rp, PasskeyUser{Handle: handle, Name: string(u.Login)}, ch.Value, response)
	if err != nil {
		return fail(err)
	}
	p.ID, p.UserID, p.Name, p.CreatedAt = s.NewID(), userID, pn, now
	return u, p, ch.Scope, nil
}

// storePasskey saves p for u within the caller's transaction, re-checking the per-account limit, and audits it.
func (s *PasskeyService) storePasskey(ctx context.Context, u domain.User, p domain.Passkey, details map[string]string) error {
	n, err := s.Repo.CountByUser(ctx, u.ID)
	if err != nil {
		return err
	}
	if err := domain.CheckPasskeyLimit(n); err != nil {
		return err
	}
	if err := s.Repo.Create(ctx, p); err != nil {
		return err
	}
	return record(ctx, s.Audit, passkeyEntry(u, KindPasskeyRegistered, p, details))
}

// Rename renames one of the user's own passkeys; another user's id is domain.ErrNotFound.
func (s *PasskeyService) Rename(ctx context.Context, userID, id, name string) (domain.Passkey, error) {
	pn, err := domain.NewPasskeyName(name)
	if err != nil {
		return domain.Passkey{}, err
	}
	var out domain.Passkey
	err = s.inTx(ctx, func(ctx context.Context) error {
		u, p, err := s.own(ctx, userID, id)
		if err != nil {
			return err
		}
		if err := s.Repo.Rename(ctx, userID, id, pn); err != nil {
			return err
		}
		old := p.Name
		p.Name = pn
		out = p
		return record(ctx, s.Audit, passkeyEntry(u, KindPasskeyRenamed, p, map[string]string{"previousName": string(old)}))
	})
	return out, err
}

// Revoke removes one of the user's passkeys unless it is their last way to sign in. A Telegram Mini App session must
// also present a fresh step-up grant for ScopePasskeyRevoke (KIN-177), used up only when the removal goes ahead;
// without one Revoke returns domain.ErrStepUpRequired.
func (s *PasskeyService) Revoke(ctx context.Context, userID string, sessionHash []byte, id string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		u, p, err := s.own(ctx, userID, id)
		if err != nil {
			return err
		}
		if err := s.guard().CheckRemoval(ctx, userID, domain.MethodPasskey); err != nil {
			return err
		}
		if err := miniAppStepUp(ctx, s.Sessions, s.StepUp, userID, sessionHash, ScopePasskeyRevoke); err != nil {
			return err
		}
		if err := s.Repo.Delete(ctx, userID, id); err != nil {
			return err
		}
		if s.GrantRevoker != nil {
			if err := s.GrantRevoker.RevokeByUser(ctx, userID); err != nil {
				return fmt.Errorf("revoking step-up grants: %w", err)
			}
		}
		return record(ctx, s.Audit, passkeyEntry(u, KindPasskeyRevoked, p, nil))
	})
}

func (s *PasskeyService) guard() SignInMethodGuard {
	if s.Guard != nil {
		return s.Guard
	}
	return &SignInGuard{Users: s.Users, Passkeys: s.Repo}
}

func (s *PasskeyService) own(ctx context.Context, userID, id string) (domain.User, domain.Passkey, error) {
	p, err := s.Repo.ByID(ctx, userID, id)
	if err != nil {
		return domain.User{}, domain.Passkey{}, err
	}
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return domain.User{}, domain.Passkey{}, fmt.Errorf("loading user: %w", err)
	}
	return u, p, nil
}

func passkeyEntry(u domain.User, kind string, p domain.Passkey, extra map[string]string) auditapp.Entry {
	d := map[string]string{"passkeyId": p.ID, "name": string(p.Name)}
	if a := p.AAGUIDString(); a != "" {
		d["aaguid"] = a
	}
	for k, v := range extra {
		d[k] = v
	}
	return auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: kind, Subject: userSubject(u.ID), Details: d}
}

func (s *PasskeyService) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Tx == nil {
		return errNoAuditLog
	}
	return s.Tx.InTx(ctx, fn)
}

func (s *PasskeyService) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}
