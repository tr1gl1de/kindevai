package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// AccountRepository changes accounts.
type AccountRepository interface {
	UserRepository
	Create(ctx context.Context, u domain.User) error // domain.ErrLoginTaken on conflict
	List(ctx context.Context) ([]domain.User, error)
	SetDisabled(ctx context.Context, id string, disabled bool) error
	SetPassword(ctx context.Context, id, hash string, mustChange bool) error
}

// SessionRevoker ends a user's sessions, optionally keeping the one with token hash keep.
type SessionRevoker interface {
	DeleteByUser(ctx context.Context, userID string, keep []byte) error
}

// CredentialRevoker ends a user's other standing credentials (KIN-644: MCP tokens).
type CredentialRevoker interface {
	DeleteByUser(ctx context.Context, userID string) error
}

// PasswordHashVerifier hashes and verifies passwords.
type PasswordHashVerifier interface {
	Hash(ctx context.Context, password string) (string, error)
	Verify(ctx context.Context, encodedHash, password string) (bool, error)
}

// StepUpConsumer uses the session's step-up grant for scope (single use); domain.ErrStepUpRequired without one.
// It runs inside the caller's transaction, so a failed change keeps the grant.
type StepUpConsumer interface {
	Consume(ctx context.Context, sessionHash []byte, scope string) error
}

// ScopeAccountPassword is the step-up scope of setting a first password on a passwordless account (KIN-170).
const ScopeAccountPassword = "account:password"

// AccountsService implements account management (Owner) and self-service password changes. Every change runs in
// one transaction with its audit event.
type AccountsService struct {
	// MCPTokens are revoked with the sessions: disable, reset, change and removal of the password (nil: none).
	MCPTokens CredentialRevoker
	Accounts  AccountRepository
	Sessions  SessionRevoker
	Tx        TxRunner
	Audit     AuditLog
	Hasher    PasswordHashVerifier
	Rand      io.Reader
	Now       func() time.Time
	NewID     func() string
	// StepUp confirms a first password on a passwordless account (KIN-170); nil refuses it (fail closed).
	StepUp StepUpConsumer
	// GrantRevoker, if set, revokes the user's step-up grants and challenges when the password changes or is
	// removed (KIN-440: a reusable grant must not outlive the credentials that earned it).
	GrantRevoker StepUpRevoker
	// Guard keeps a sign-in method when the password is removed (KIN-151); nil counts the password alone, so
	// removal fails closed.
	Guard *SignInGuard
}

// CheckOwner refuses everyone but the Owner. Handlers call it before a step-up (KIN-441), so a user who may not
// act at all gets the plain refusal and never a confirmation prompt.
func CheckOwner(p auth.Principal) error { return ownerOnly(p) }

// CheckAccountChange refuses a change of account userID before a step-up (KIN-441): anyone but the Owner, and an
// unknown account (domain.ErrNotFound).
func (s *AccountsService) CheckAccountChange(ctx context.Context, actor auth.Principal, userID string) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	_, err := s.Accounts.ByID(ctx, userID)
	return err
}

func ownerOnly(p auth.Principal) error {
	if !p.Owner {
		return domain.ErrForbidden
	}
	return nil
}

// CheckCreateUser refuses creating an account before a step-up (KIN-441): not the Owner, an invalid login, a login
// already taken (domain.ErrLoginTaken). It creates nothing.
func (s *AccountsService) CheckCreateUser(ctx context.Context, actor auth.Principal, login string) error {
	_, err := s.newLogin(ctx, actor, login)
	return err
}

func (s *AccountsService) newLogin(ctx context.Context, actor auth.Principal, login string) (domain.Login, error) {
	if err := ownerOnly(actor); err != nil {
		return "", err
	}
	l, err := domain.NewLogin(login)
	if err != nil {
		return "", err
	}
	if _, err := s.Accounts.ByLogin(ctx, l); err == nil {
		return "", domain.ErrLoginTaken
	} else if !errors.Is(err, domain.ErrNotFound) {
		return "", fmt.Errorf("checking login: %w", err)
	}
	return l, nil
}

// CreateUser adds an account with a server-generated temporary password, returned once for the Owner to hand over.
func (s *AccountsService) CreateUser(ctx context.Context, actor auth.Principal, login string) (domain.User, string, error) {
	l, err := s.newLogin(ctx, actor, login)
	if err != nil {
		return domain.User{}, "", err
	}
	temp, hash, err := s.temporary(ctx)
	if err != nil {
		return domain.User{}, "", err
	}
	u := domain.User{ID: s.NewID(), Login: l, PasswordHash: hash, Role: domain.RoleUser, CreatedAt: s.Now(), MustChangePassword: true}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Accounts.Create(ctx, u); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUserCreated,
			Subject: userSubject(u.ID), Details: map[string]string{"login": string(u.Login)}})
	})
	if err != nil {
		return domain.User{}, "", err
	}
	return u, temp, nil
}

func (s *AccountsService) temporary(ctx context.Context) (plain, hash string, err error) {
	plain, err = domain.NewTemporaryPassword(s.Rand)
	if err != nil {
		return "", "", err
	}
	hash, err = s.Hasher.Hash(ctx, plain)
	if err != nil {
		return "", "", fmt.Errorf("hashing password: %w", err)
	}
	return plain, hash, nil
}

// ListUsers returns all accounts (Owner only).
func (s *AccountsService) ListUsers(ctx context.Context, actor auth.Principal) ([]domain.User, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	return s.Accounts.List(ctx)
}

// User returns one account (Owner only; domain.ErrNotFound), for the security review (KIN-199).
func (s *AccountsService) User(ctx context.Context, actor auth.Principal, userID string) (domain.User, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.User{}, err
	}
	return s.Accounts.ByID(ctx, userID)
}

// SetDisabled disables or re-enables an account; disabling ends all its sessions. The Owner cannot be disabled.
func (s *AccountsService) SetDisabled(ctx context.Context, actor auth.Principal, userID string, disabled bool) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	u, err := s.Accounts.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.Role == domain.RoleOwner {
		return &domain.ValidationError{Field: "user", Code: "owner_cannot_be_disabled"}
	}
	kind := KindUserEnabled
	if disabled {
		kind = KindUserDisabled
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Accounts.SetDisabled(ctx, userID, disabled); err != nil {
			return fmt.Errorf("updating account: %w", err)
		}
		// Revoke on disable, and again on re-enable: a login that raced with the disable could have created a
		// session after the first revocation, which must not come back to life.
		if err := s.Sessions.DeleteByUser(ctx, userID, nil); err != nil {
			return fmt.Errorf("revoking sessions: %w", err)
		}
		if err := revokeCredentials(ctx, s.MCPTokens, userID); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: kind,
			Subject: userSubject(u.ID), Details: map[string]string{"login": string(u.Login)}})
	})
}

// ResetPassword gives an account a new temporary password and ends its sessions.
func (s *AccountsService) ResetPassword(ctx context.Context, actor auth.Principal, userID string) (string, error) {
	if err := ownerOnly(actor); err != nil {
		return "", err
	}
	u, err := s.Accounts.ByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if u.Role == domain.RoleOwner {
		// The Owner changes their own password with the current one; a reset would also sign the Owner out.
		return "", &domain.ValidationError{Field: "user", Code: "owner_cannot_be_reset"}
	}
	temp, hash, err := s.temporary(ctx)
	if err != nil {
		return "", err
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Accounts.SetPassword(ctx, userID, hash, true); err != nil {
			return fmt.Errorf("updating password: %w", err)
		}
		if err := s.Sessions.DeleteByUser(ctx, userID, nil); err != nil {
			return fmt.Errorf("revoking sessions: %w", err)
		}
		if err := revokeCredentials(ctx, s.MCPTokens, userID); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUserPasswordReset,
			Subject: userSubject(u.ID), Details: map[string]string{"login": string(u.Login)}})
	})
	if err != nil {
		return "", err
	}
	return temp, nil
}

// ChangePassword lets a user set their own password after proving the current one. Other sessions end; the
// session identified by keepSession (the caller's) stays signed in. A passwordless account (KIN-149) has no
// current password to prove: its first password needs the session's step-up grant for ScopeAccountPassword
// instead (KIN-170), and current is ignored.
func (s *AccountsService) ChangePassword(ctx context.Context, actor auth.Principal, current, next string, keepSession []byte) error {
	u, err := s.Accounts.ByID(ctx, actor.UserID)
	if err != nil {
		return err
	}
	if !u.HasPassword() {
		return s.setFirstPassword(ctx, actor, u, next, keepSession)
	}
	ok, err := s.Hasher.Verify(ctx, u.PasswordHash, current)
	if err != nil {
		return fmt.Errorf("verifying password: %w", err)
	}
	if !ok {
		return domain.ErrInvalidCredentials
	}
	if err := domain.ValidatePassword(next, u.Login); err != nil {
		return err
	}
	if next == current {
		return &domain.ValidationError{Field: "newPassword", Code: "password_reused"}
	}
	hash, err := s.Hasher.Hash(ctx, next)
	if err != nil {
		return fmt.Errorf("hashing password: %w", err)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		return s.storePassword(ctx, actor, u, hash, keepSession, "current_password")
	})
}

// setFirstPassword validates the password before the grant is touched, so a refused password keeps it.
func (s *AccountsService) setFirstPassword(ctx context.Context, actor auth.Principal, u domain.User, next string, keepSession []byte) error {
	if s.StepUp == nil {
		return domain.ErrStepUpRequired
	}
	if err := domain.ValidatePassword(next, u.Login); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, next)
	if err != nil {
		return fmt.Errorf("hashing password: %w", err)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		// Re-read inside the transaction: a password set meanwhile (another session) must be proven instead.
		cur, err := s.Accounts.ByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if cur.HasPassword() {
			return domain.ErrPasswordAlreadySet
		}
		if err := s.StepUp.Consume(ctx, keepSession, ScopeAccountPassword); err != nil {
			return err
		}
		return s.storePassword(ctx, actor, u, hash, keepSession, "step_up")
	})
}

// revokeGrants drops the user's step-up grants and challenges, the kept session's included (KIN-440).
func (s *AccountsService) revokeGrants(ctx context.Context, userID string) error {
	if s.GrantRevoker == nil {
		return nil
	}
	if err := s.GrantRevoker.RevokeByUser(ctx, userID); err != nil {
		return fmt.Errorf("revoking step-up grants: %w", err)
	}
	return nil
}

// storePassword saves hash, ends the user's other sessions and audits the change with how it was authorised.
func (s *AccountsService) storePassword(ctx context.Context, actor auth.Principal, u domain.User, hash string, keepSession []byte, method string) error {
	if err := s.Accounts.SetPassword(ctx, u.ID, hash, false); err != nil {
		return fmt.Errorf("updating password: %w", err)
	}
	if err := s.Sessions.DeleteByUser(ctx, u.ID, keepSession); err != nil {
		return fmt.Errorf("revoking other sessions: %w", err)
	}
	if err := s.revokeGrants(ctx, u.ID); err != nil {
		return err
	}
	if err := revokeCredentials(ctx, s.MCPTokens, u.ID); err != nil {
		return err
	}
	return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUserPasswordChanged,
		Subject: userSubject(u.ID), Details: map[string]string{"method": method}})
}

// RemovePassword makes the actor's account passwordless after they prove the current password (KIN-151). It is
// refused with domain.ErrLastSignInMethod unless a passkey or a linked Telegram account remains, and with
// domain.ErrPasskeyOnlyNeedsTwo when only passkeys would remain and there are fewer than two (KIN-443). Other sessions
// end; the caller's (keepSession) stays signed in.
func (s *AccountsService) RemovePassword(ctx context.Context, actor auth.Principal, current string, keepSession []byte) error {
	u, err := s.Accounts.ByID(ctx, actor.UserID)
	if err != nil {
		return err
	}
	if !u.HasPassword() {
		return domain.ErrPasswordNotSet
	}
	ok, err := s.Hasher.Verify(ctx, u.PasswordHash, current)
	if err != nil {
		return fmt.Errorf("verifying password: %w", err)
	}
	if !ok {
		return domain.ErrInvalidCredentials
	}
	guard := s.Guard
	if guard == nil {
		guard = &SignInGuard{Users: s.Accounts}
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		// Re-read inside the transaction: the password may have changed meanwhile in another session.
		cur, err := s.Accounts.ByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if cur.PasswordHash != u.PasswordHash {
			return domain.ErrInvalidCredentials
		}
		m, err := guard.Methods(ctx, u.ID)
		if err != nil {
			return err
		}
		if err := m.CanRemove(domain.MethodPassword); err != nil {
			return err
		}
		if err := s.Accounts.SetPassword(ctx, u.ID, "", false); err != nil {
			return fmt.Errorf("removing password: %w", err)
		}
		if err := s.Sessions.DeleteByUser(ctx, u.ID, keepSession); err != nil {
			return fmt.Errorf("revoking other sessions: %w", err)
		}
		if err := s.revokeGrants(ctx, u.ID); err != nil {
			return err
		}
		if err := revokeCredentials(ctx, s.MCPTokens, u.ID); err != nil {
			return err
		}
		if err := record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUserPasswordRemoved,
			Subject: userSubject(u.ID)}); err != nil {
			return err
		}
		if m.Password = false; !m.PasskeyOnly() {
			return nil
		}
		// KIN-443: the user opted into passkey-only sign-in (the guard made sure they keep two or more).
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindPasskeyOnlyEnabled,
			Subject: userSubject(u.ID), Details: map[string]string{"passkeys": strconv.Itoa(m.Passkeys)}})
	})
}

func revokeCredentials(ctx context.Context, c CredentialRevoker, userID string) error {
	if c == nil {
		return nil
	}
	if err := c.DeleteByUser(ctx, userID); err != nil {
		return fmt.Errorf("revoking tokens: %w", err)
	}
	return nil
}
